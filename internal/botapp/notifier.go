package botapp

import (
	"context"
	"errors"
	"fmt"
	"github.com/omniflow/omniflow/internal/installsettings"
	"html"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/analytics"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/remnawave"
	"github.com/omniflow/omniflow/internal/smartsubpg"
)

const notificationInterval = 15 * time.Minute

// supportReplyInterval is how often pending support replies are pushed. A reply
// is the one message a customer is actively waiting for, so it does not wait
// for the lifecycle pass.
const supportReplyInterval = 30 * time.Second

// notificationBatch bounds one pass so a large installation degrades in
// throughput rather than in latency for everyone.
const notificationBatch = 200

// broadcastInterval is how often the broadcast loop looks for campaign
// recipients and announcements when it has drained everything it found. While
// there is a backlog it does not wait at all: it reads the next batch as soon
// as the last one is sent, and the sender's pacer is what sets the rate.
const broadcastInterval = 30 * time.Second

type notificationCandidate struct {
	UserID               string
	TelegramID           int64
	RemnawaveID          int64
	Locale               string
	ExpiryNotifications  bool
	TrafficNotifications bool
	RenewalNotifications bool
	NewsNotifications    bool
	ServerNotifications  bool
	MarketingEnabled     bool
	QuietHoursStart      pgtype.Int2
	QuietHoursEnd        pgtype.Int2
	Timezone             string
	DeliveryStatus       string
	RetryAfter           pgtype.Timestamptz
	MarketingSent        int
	// MarketingSentLong counts the same messages over the longer window.
	MarketingSentLong int
	// Suppressed is true when a row in communication_suppressions names this
	// customer — their own unsubscribe, or an operator's bounce or complaint
	// finding. It stops every marketing-class message regardless of what the
	// consent flag says, because a suppression is exactly the thing that is
	// meant to survive the flag being toggled back on by accident.
	Suppressed bool
}

func (candidate notificationCandidate) quietHours() commerce.QuietHours {
	if !candidate.QuietHoursStart.Valid || !candidate.QuietHoursEnd.Valid {
		return commerce.QuietHours{}
	}
	return commerce.QuietHours{Configured: true, StartHour: int(candidate.QuietHoursStart.Int16), EndHour: int(candidate.QuietHoursEnd.Int16), Location: loadLocation(candidate.Timezone)}
}

// kindEnabled maps a notification kind onto the customer's preference. Payment,
// fulfillment, support, and referral messages are consequences of the customer's
// own actions and have no opt-out.
func kindEnabled(kind string, candidate notificationCandidate) bool {
	switch kind {
	case "expiry":
		return candidate.ExpiryNotifications
	case "traffic":
		return candidate.TrafficNotifications
	case "renewal", "grace", "recovery", "trial", "reminder":
		return candidate.RenewalNotifications
	case "news", "announcement", "incident", "maintenance":
		return candidate.NewsNotifications
	case "server":
		return candidate.ServerNotifications
	case "marketing":
		return candidate.MarketingEnabled
	default:
		return true
	}
}

// Notifier delivers every customer notification the bot owns, applying consent,
// per-kind preferences, quiet hours, and marketing frequency caps before any
// message reaches Telegram.
type Notifier struct {
	logger    *slog.Logger
	sender    *Sender
	store     *PostgresStore
	remnawave remnawave.Service
	commerce  *Commerce
	settings  CommerceSettings
	clock     func() time.Time
	// smartSubscription tracks country outages for the server notices; nil
	// sends none.
	smartSubscription *smartsubpg.Service
	// outagesTrackedAt is when node status was last read for outages; only
	// the broadcast loop touches it.
	outagesTrackedAt time.Time
	// notices is the operator wording in force for the current pass. The zero
	// value means "shipped defaults", so a notifier that has never refreshed —
	// or one whose refresh failed — still sends every notice.
	notices notices
	// botUsername builds {{referral_link}}. Empty leaves the link empty.
	botUsername string
	// installation supplies the zone dates are written in for customers who
	// chose none; nil writes them in UTC.
	installation *installsettings.Reader
	// analytics asks for support marks; nil asks nothing. See analytics.go.
	analytics *analytics.Service
}

// SetBotUsername names the bot, which a broadcast's {{referral_link}} needs.
func (notifier *Notifier) SetBotUsername(username string) {
	notifier.botUsername = username
}

// refreshNotices reloads the operator wording for this pass.
//
// A failure keeps whatever was in force rather than clearing it. Falling back
// to the shipped defaults on a transient database error would change what every
// customer reads because one query timed out, and the previous pass's wording
// is far closer to correct than that.
func (notifier *Notifier) refreshNotices(ctx context.Context) {
	loaded, err := notifier.store.loadNotices(ctx)
	if err != nil {
		notifier.logger.Warn("notice override lookup failed", "error", err)
		return
	}
	notifier.notices = loaded
}

// NewNotifier builds the notification pipeline. A nil commerce service disables
// the commerce-dependent notifications and leaves the v0.2 alerts running.
func NewNotifier(logger *slog.Logger, sender *Sender, store *PostgresStore, service remnawave.Service, commerceService *Commerce, settings CommerceSettings) *Notifier {
	if sender != nil {
		sender.SetRate(settings.DeliveryRate)
	}
	return &Notifier{logger: logger, sender: sender, store: store, remnawave: service, commerce: commerceService, settings: settings, clock: time.Now}
}

// Run delivers notifications until the context is cancelled.
//
// Three loops run side by side. Support replies have their own short cadence.
// Campaigns and announcements have their own loop that drains as fast as the
// sender's pacer allows, rather than two hundred of each per fifteen-minute
// pass — eight hundred messages an hour, which a campaign to a large audience
// took days to get through. The lifecycle pass, which walks every customer and
// asks Remnawave about each, keeps its fifteen minutes.
func (notifier *Notifier) Run(ctx context.Context) {
	go notifier.runSupportReplies(ctx)
	go notifier.runBroadcasts(ctx)
	notifier.runLifecyclePass(ctx)
	ticker := time.NewTicker(notificationInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			notifier.runLifecyclePass(ctx)
		}
	}
}

// RunOnce executes one lifecycle pass and one broadcast drain. Support replies
// are not part of it: they are pushed by runSupportReplies, and a second
// deliverer here would race it for the same messages.
func (notifier *Notifier) RunOnce(ctx context.Context) {
	notifier.runLifecyclePass(ctx)
	notifier.drainBroadcasts(ctx)
	notifier.deliverGifts(ctx)
	// Event notices are claimed through notification_deliveries, so this pass
	// and the frequent one cannot both send the same notice.
	notifier.deliverEventNotices(ctx)
}

// runLifecyclePass sends the operator tests, the dunning notices, and every
// customer's lifecycle alerts.
func (notifier *Notifier) runLifecyclePass(ctx context.Context) {
	// The operator's wording is read once and used for every message in this
	// pass. A save halfway through a batch takes effect on the next one, which
	// is both cheaper than a query per message and more coherent: a hundred
	// expiry warnings sent together say the same thing.
	notifier.refreshNotices(ctx)
	notifier.deliverTests(ctx)
	notifier.deliverDirectMessages(ctx)
	notifier.deliverDunning(ctx)
	notifier.DeliverReminders(ctx)
	// Every reachable customer is visited, one page at a time. The page is what
	// bounds memory; the walk is what makes the pass reach the customer whose
	// identifier sorts last, which a single bounded read never did.
	err := walkCandidatePages(ctx, notificationBatch, func(ctx context.Context, after string, limit int) ([]notificationCandidate, error) {
		return notifier.store.notificationCandidates(ctx, notifier.marketingWindows(), after, limit)
	}, func(candidate notificationCandidate) bool {
		notifier.deliverLifecycle(ctx, candidate)
		return ctx.Err() == nil && !notifier.paused()
	})
	if err != nil {
		notifier.logger.Error("notification candidate lookup failed", "error", err)
	}
}

// runBroadcasts drains campaigns and announcements until the context ends.
func (notifier *Notifier) runBroadcasts(ctx context.Context) {
	for {
		notifier.drainBroadcasts(ctx)
		wait := broadcastInterval
		if until, paused := notifier.sender.Paused(); paused {
			wait = max(wait, time.Until(until))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// drainBroadcasts sends campaign and announcement batches back to back while
// either still comes back full, and stops when both are short, when the
// context ends, or when Telegram has paused the bot.
func (notifier *Notifier) drainBroadcasts(ctx context.Context) {
	// The operator's pinned message goes out a batch per drain, beside the
	// campaigns, and a retired one is unpinned.
	notifier.deliverPinned(ctx)
	for ctx.Err() == nil && !notifier.paused() {
		// A maintenance notice is time-sensitive, so it goes ahead of the
		// campaigns in each round.
		maintenance := notifier.deliverMaintenance(ctx)
		outages := notifier.deliverOutages(ctx)
		campaigns := notifier.deliverCampaigns(ctx)
		announcements := notifier.deliverNews(ctx)
		if maintenance < notificationBatch && outages < notificationBatch && campaigns < notificationBatch &&
			announcements < notificationBatch {
			return
		}
	}
}

// paused reports whether the sender is waiting out a long Telegram pause.
func (notifier *Notifier) paused() bool {
	if notifier.sender == nil {
		return false
	}
	_, paused := notifier.sender.Paused()
	return paused
}

// walkCandidatePages reads every candidate in identifier order, a page at a
// time, and hands each one to visit until visit declines to continue or a page
// comes back short.
//
// The cursor is the last identifier of the previous page rather than an
// offset, so a customer who appears or disappears mid-pass shifts nothing for
// the customers after them. Memory is bounded by one page whatever the size of
// the installation.
func walkCandidatePages(
	ctx context.Context, batch int,
	page func(ctx context.Context, after string, limit int) ([]notificationCandidate, error),
	visit func(candidate notificationCandidate) bool,
) error {
	if batch <= 0 {
		batch = notificationBatch
	}
	after := ""
	for {
		if ctx.Err() != nil {
			return nil
		}
		candidates, err := page(ctx, after, batch)
		if err != nil {
			return err
		}
		for _, candidate := range candidates {
			if !visit(candidate) {
				return nil
			}
		}
		if len(candidates) < batch {
			return nil
		}
		last := candidates[len(candidates)-1].UserID
		if last == "" || last == after {
			// A page that cannot move the cursor would be read forever.
			return nil
		}
		after = last
	}
}

// deliverLifecycle walks every subscription a customer owns. Alerts are keyed
// per subscription, so a busy subscription can never suppress a quiet one's
// expiry or traffic notice, and every message names the subscription it is
// about as soon as the customer holds more than one.
func (notifier *Notifier) deliverLifecycle(ctx context.Context, candidate notificationCandidate) {
	locale := localeFrom(candidate.Locale)
	subscriptions, err := notifier.store.Subscriptions(ctx, candidate.UserID, locale)
	if err != nil {
		notifier.logger.Warn("subscription lookup failed for notifications", "error", err)
		return
	}
	if len(subscriptions) == 0 {
		// A customer imported before v0.5 may still have only the
		// customer-level Remnawave mapping. Alerts keep working for them.
		notifier.deliverSubscriptionAlerts(ctx, candidate, SubscriptionSummary{RemnawaveID: candidate.RemnawaveID}, locale, false)
		return
	}
	named := len(subscriptions) > 1
	for _, subscription := range subscriptions {
		if ctx.Err() != nil {
			return
		}
		notifier.deliverSubscriptionAlerts(ctx, candidate, subscription, locale, named)
	}
}

func (notifier *Notifier) deliverSubscriptionAlerts(ctx context.Context, candidate notificationCandidate, subscription SubscriptionSummary, locale Locale, named bool) {
	// The entitlement is resolved first because it decides which end-of-term
	// reminder the customer gets. Both schedules used to run, and a customer
	// with an entitlement received an "expiry" countdown from Remnawave's
	// expireAt and a "renewal" countdown from the entitlement's endsAt — eight
	// messages for one event, two of them on most days.
	var entitlement Entitlement
	if notifier.commerce != nil {
		resolved, err := notifier.store.EntitlementForSubscription(ctx, candidate.UserID, subscription.ID, locale, notifier.settings.Currency)
		if err != nil {
			notifier.logger.Warn("entitlement lookup failed for notifications", "error", err)
			// An unreadable entitlement is not an absent one. Nothing is sent
			// from either schedule this pass rather than risk the duplicate.
			return
		}
		entitlement = resolved
	}
	plan := reminderPlan(entitlement.Found)

	if subscription.RemnawaveID > 0 {
		user, lookupErr := notifier.remnawave.User(ctx, subscription.RemnawaveID)
		if lookupErr != nil {
			notifier.logger.Warn("notification user lookup failed", "error", lookupErr)
		} else {
			if plan.ExpiryFromRemnawave {
				notifier.maybeSendExpiry(ctx, candidate, subscription, user, locale, named)
			}
			notifier.maybeSendTraffic(ctx, candidate, subscription, user, locale, named)
		}
	}
	if !entitlement.Found {
		return
	}
	if named {
		entitlement.SubscriptionLabel = subscription.Label
	}
	now := notifier.clock().UTC()
	if offset, due := renewalReminderDue(now, entitlement.EndsAt, notifier.settings.Notifications); due && plan.RenewalFromEntitlement {
		dedupe := fmt.Sprintf("%s:%d", entitlement.ID, offset)
		notifier.deliver(ctx, candidate, subscription.ID, "renewal", dedupe, renewalReminderView(notifier.notices, locale, notifier.zone(ctx, candidate), entitlement, offset))
	}
	// A trial gets one more warning, hours rather than days before its end, so
	// a customer on a short trial hears about it before it is over.
	if commerce.TrialEndingDue(now, entitlement.EndsAt, entitlement.PlanKind, entitlement.TrialWarningHours) {
		notifier.deliver(ctx, candidate, subscription.ID, "trial", entitlement.ID+":ending", trialEndingView(locale, entitlement, now))
	}
	if entitlement.GracePeriod > 0 && !now.Before(entitlement.EndsAt) && now.Before(entitlement.EndsAt.Add(entitlement.GracePeriod)) {
		notifier.deliver(ctx, candidate, subscription.ID, "grace", entitlement.ID, gracePeriodView(notifier.notices, locale, notifier.zone(ctx, candidate), entitlement))
	}
	if commerce.RecoveryDue(now, entitlement.EndsAt, entitlement.GracePeriod, notifier.settings.RecoveryWindow) {
		notifier.deliver(ctx, candidate, subscription.ID, "recovery", entitlement.ID, recoveryView(notifier.notices, locale, entitlement))
	}
	notifier.maybeSendWinback(ctx, candidate, subscription.ID, entitlement, locale, now)
	notifier.deliverFulfillment(ctx, candidate, subscription.ID, entitlement, locale)
}

// reminderSchedule names which end-of-term countdown a subscription gets.
type reminderSchedule struct {
	// ExpiryFromRemnawave sends the `expiry` reminders computed from Remnawave's
	// expireAt, rounded up to whole days.
	ExpiryFromRemnawave bool
	// RenewalFromEntitlement sends the `renewal` reminders computed from the
	// entitlement's endsAt, in whole days remaining.
	RenewalFromEntitlement bool
}

// reminderPlan picks exactly one countdown for a subscription.
//
// A subscription Omniflow sold has an entitlement, and the entitlement is the
// record of what the customer paid for and when it ends; its reminder can offer
// renewal and name the plan. A legacy subscription imported before commerce —
// a Remnawave user with no entitlement behind it — has only Remnawave's expiry
// to go on. The two are never both sent: they count the same days two ways and
// would arrive as two messages about one event.
func reminderPlan(hasEntitlement bool) reminderSchedule {
	return reminderSchedule{
		ExpiryFromRemnawave:    !hasEntitlement,
		RenewalFromEntitlement: hasEntitlement,
	}
}

// deliverFulfillment tells a customer when provisioning finished, or when it is
// taking long enough that they deserve an explanation. The payment is never at
// risk in either case.
func (notifier *Notifier) deliverFulfillment(ctx context.Context, candidate notificationCandidate, subscriptionID string, entitlement Entitlement, locale Locale) {
	status, err := notifier.store.LatestFulfillmentStatus(ctx, entitlement.ID)
	if err != nil {
		notifier.logger.Warn("fulfillment status lookup failed", "error", err)
		return
	}
	switch status {
	case "succeeded":
		notifier.deliver(ctx, candidate, subscriptionID, "fulfillment", entitlement.ID+":succeeded", fulfillmentAlertView(notifier.notices, locale, notifier.zone(ctx, candidate), true, entitlement))
	case "failed":
		notifier.deliver(ctx, candidate, subscriptionID, "fulfillment", entitlement.ID+":failed", fulfillmentAlertView(notifier.notices, locale, notifier.zone(ctx, candidate), false, entitlement))
	}
}

func (notifier *Notifier) maybeSendExpiry(ctx context.Context, candidate notificationCandidate, subscription SubscriptionSummary, user remnawave.User, locale Locale, named bool) {
	days := int(math.Ceil(time.Until(user.ExpireAt).Hours() / 24))
	if days < 0 {
		days = 0
	}
	if !notifier.settings.Notifications.expiryDue(days) {
		return
	}
	dedupe := fmt.Sprintf("%s:%d", user.ExpireAt.UTC().Format(time.DateOnly), days)
	notifier.deliver(ctx, candidate, subscription.ID, "expiry", dedupe, expiryAlertView(notifier.notices, locale, days, subscriptionLabelFor(subscription, named)))
}

func (notifier *Notifier) maybeSendTraffic(ctx context.Context, candidate notificationCandidate, subscription SubscriptionSummary, user remnawave.User, locale Locale, named bool) {
	if user.TrafficLimitBytes <= 0 {
		return
	}
	percent := int64(math.Floor(float64(user.Traffic.UsedBytes) / float64(user.TrafficLimitBytes) * 100))
	threshold := notifier.settings.Notifications.trafficThreshold(percent)
	if threshold == 0 {
		return
	}
	dedupe := fmt.Sprintf("%d:%d:%s", threshold, user.TrafficLimitBytes, user.ExpireAt.UTC().Format(time.DateOnly))
	notifier.deliver(ctx, candidate, subscription.ID, "traffic", dedupe, trafficAlertView(notifier.notices, locale, percent, subscriptionLabelFor(subscription, named)))
}

// subscriptionLabelFor returns the label an alert should carry, or an empty
// string when the customer holds exactly one subscription and naming it would
// only add noise.
func subscriptionLabelFor(subscription SubscriptionSummary, named bool) string {
	if !named {
		return ""
	}
	return subscription.Label
}

// runSupportReplies pushes operator and system messages on their own cadence.
//
// A support reply is the one message a customer is actively waiting for, and
// fifteen minutes is the wrong unit for it. The loop is separate from the
// lifecycle pass rather than a shorter interval on the whole pass, because the
// lifecycle pass walks every customer and calls Remnawave for each one, which is
// not something to do every half minute.
//
// Shop notices ride the same loop for the same reason: "your Stars arrived" is
// news a customer is waiting for, and it is a cheap query rather than a walk
// over every customer.
func (notifier *Notifier) runSupportReplies(ctx context.Context) {
	notifier.deliverSupportReplies(ctx)
	notifier.deliverGoodsNotices(ctx)
	notifier.deliverGifts(ctx)
	notifier.DeliverPanelEvents(ctx)
	notifier.deliverEventNotices(ctx)
	notifier.deliverRatingRequests(ctx)
	ticker := time.NewTicker(supportReplyInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			notifier.deliverSupportReplies(ctx)
			notifier.deliverGoodsNotices(ctx)
			notifier.deliverGifts(ctx)
			notifier.DeliverPanelEvents(ctx)
			notifier.deliverEventNotices(ctx)
			notifier.deliverRatingRequests(ctx)
		}
	}
}

// deliverSupportReplies pushes one batch of pending support messages.
//
// Every message leaves the batch in a durable state. A message to a customer
// the bot cannot reach — no Telegram identity, a blocked bot, a deleted
// account — is recorded as undeliverable rather than left for the next pass,
// which is what keeps one unreachable customer from parking the whole queue.
// The message itself stays unread on the web, where that customer will read it.
func (notifier *Notifier) deliverSupportReplies(ctx context.Context) {
	replies, err := notifier.store.PendingOperatorReplies(ctx, notificationBatch)
	if err != nil {
		notifier.logger.Error("operator reply lookup failed", "error", err)
		return
	}
	for _, reply := range replies {
		if ctx.Err() != nil {
			return
		}
		if reply.TelegramID == 0 {
			notifier.resolveSupportReply(ctx, reply, "suppressed", "no_telegram")
			continue
		}
		view := supportReplyView(localeFrom(reply.Locale), reply)
		sendErr := notifier.sender.Send(ctx, reply.CustomerID, reply.TelegramID, view)
		if sendErr == nil {
			// Delivery is marked only after Telegram accepted the message, and
			// the mark is what raises the unread counter, so a retry cannot
			// double-count.
			if err := notifier.store.MarkOperatorReplyDelivered(ctx, reply.MessageID); err != nil {
				notifier.logger.Error("operator reply delivery bookkeeping failed", "ticket_id", reply.TicketID, "error", err)
			}
			continue
		}
		status, code := classifySupportFailure(sendErr)
		notifier.logger.Warn("operator reply delivery failed",
			"ticket_id", reply.TicketID, "code", code, "outcome", status)
		notifier.resolveSupportReply(ctx, reply, status, code)
	}
}

// classifySupportFailure decides whether a failed push is worth another try.
// The codes that end retrying are the ones the delivery-state table also treats
// as final: a customer who blocked the bot cannot be reached by trying harder.
func classifySupportFailure(err error) (status, code string) {
	code = "telegram_unavailable"
	var classified *DeliveryError
	if errors.As(err, &classified) {
		code = classified.Code
	}
	if _, retryable := commerce.ClassifyTelegramFailure(code); retryable {
		return "failed", code
	}
	return "suppressed", code
}

func (notifier *Notifier) resolveSupportReply(ctx context.Context, reply PendingOperatorReply, status, code string) {
	var err error
	if status == "suppressed" {
		err = notifier.store.MarkOperatorReplyUndeliverable(ctx, reply.MessageID, code)
	} else {
		err = notifier.store.MarkOperatorReplyFailed(ctx, reply.MessageID, code)
	}
	if err != nil {
		notifier.logger.Error("operator reply delivery bookkeeping failed", "ticket_id", reply.TicketID, "error", err)
	}
}

// deliverCampaigns sends the next slice of every running campaign.
//
// Every recipient goes through the same delivery policy a lifecycle alert does:
// consent, quiet hours, the marketing frequency cap, and Telegram delivery
// health. That is the reason delivery lives here rather than in the campaign
// runner — duplicating the policy would mean two places that can disagree about
// whether a customer may be messaged.
//
// A recipient the policy refuses is recorded as suppressed with the reason,
// never silently dropped. An operator reviewing a campaign's reach needs to see
// that four hundred people were on the list and not contacted, and why.
//
// It returns how many recipients the batch held, which is what tells the
// broadcast loop whether to read the next one straight away.
func (notifier *Notifier) deliverCampaigns(ctx context.Context) int {
	messages, err := notifier.store.PendingCampaignMessages(ctx, notificationBatch)
	if err != nil {
		notifier.logger.Error("campaign message lookup failed", "error", err)
		return 0
	}
	if len(messages) == 0 {
		return 0
	}
	// Recipients are resolved one at a time rather than through a snapshot of
	// every reachable customer: the batch is already bounded, and a snapshot
	// bounded to the same size would silently miss whoever sorted past it.
	lookup := notifier.candidateLookup()

	for _, message := range messages {
		if ctx.Err() != nil || notifier.paused() {
			return len(messages)
		}
		if reason, errorCode, unreachable := campaignUnreachable(message); unreachable {
			notifier.resolveCampaign(ctx, message, "suppressed", reason, errorCode)
			continue
		}
		candidate, known, err := lookup(ctx, message.CustomerID)
		if err != nil {
			notifier.logger.Error("notification candidate lookup failed", "error", err)
			return len(messages)
		}
		if !known {
			// The customer stopped being reachable between the two reads.
			notifier.resolveCampaign(ctx, message, "suppressed", "no_telegram", "")
			continue
		}
		policy := commerce.DeliveryPolicy{
			KindEnabled:               kindEnabled("marketing", candidate),
			MarketingConsent:          candidate.MarketingEnabled,
			QuietHours:                candidate.quietHours(),
			MarketingSentInWindow:     candidate.MarketingSent,
			MarketingFrequencyCap:     notifier.settings.MarketingFrequencyCap,
			FrequencyWindow:           notifier.settings.MarketingWindow,
			MarketingSentInLongWindow: candidate.MarketingSentLong,
			MarketingLongCap:          notifier.settings.MarketingLongCap,
			LongWindow:                notifier.settings.MarketingLongWindow,
			DeliveryStatus:            candidate.DeliveryStatus,
			RetryAfter:                candidate.RetryAfter.Time,
		}
		decision, err := commerce.EvaluateDelivery(notifier.clock().UTC(), message.Class, policy)
		if err != nil {
			// A template class the policy does not know will not become known
			// on the next pass. Leaving the row queued kept the campaign
			// running for ever; it is recorded as failed instead.
			notifier.logger.Error("campaign classification failed", "error", err)
			notifier.resolveCampaign(ctx, message, "failed", "", "classification_failed")
			continue
		}
		decision = applySuppression(decision, candidate)
		if !decision.Allow {
			notifier.resolveCampaign(ctx, message, "suppressed", campaignSuppression(decision), "")
			continue
		}

		values, err := notifier.store.templateValues(ctx, message.CustomerID, message.Locale,
			notifier.settings.Currency, notifier.botUsername, notifier.clock().UTC())
		if err != nil {
			// A recipient whose values cannot be read is retried next batch
			// rather than sent a message with holes in it.
			notifier.logger.Error("campaign variables could not be read", "error", err)
			return len(messages)
		}
		body := renderTemplate(message.Body, escapedValues(values))
		view := View{Text: body, Photo: message.Photo, Keyboard: campaignKeyboard(message.Buttons)}
		if message.Subject != "" {
			view.Text = "<b>" + html.EscapeString(renderTemplate(message.Subject, values)) + "</b>\n\n" + body
		}
		if sendErr := notifier.sender.Send(
			ctx, message.CustomerID, message.TelegramID, view,
		); sendErr != nil {
			if _, flood := floodDeferral(sendErr); flood {
				// Telegram paused the whole bot. The recipient is left queued
				// for the next batch; it is not their failure.
				return len(messages)
			}
			notifier.resolveCampaign(ctx, message, "failed", "", "send_failed")
			continue
		}
		notifier.resolveCampaign(ctx, message, "sent", "", "")
	}
	return len(messages)
}

// campaignUnreachable decides, from the batch row alone, whether a recipient
// can be messaged at all, and the reason recorded when not. A customer with
// no Telegram identity, one whose account is no longer active, and one whose
// chat is known to refuse messages are each resolved rather than left queued.
func campaignUnreachable(message PendingCampaignMessage) (reason, errorCode string, unreachable bool) {
	switch {
	case !message.Active:
		return "no_telegram", "account_inactive", true
	case message.TelegramID == 0:
		return "no_telegram", "", true
	}
	switch message.DeliveryStatus {
	case "blocked", "deactivated", "not_started":
		return "delivery_blocked", "", true
	}
	return "", "", false
}

// resolveCampaign records one recipient's outcome, logging rather than
// retrying: the message has already been sent by the time this runs, and a
// retry would send it again.
func (notifier *Notifier) resolveCampaign(
	ctx context.Context, message PendingCampaignMessage, status, suppression, errorCode string,
) {
	if err := notifier.store.ResolveCampaignRecipient(
		ctx, message.CampaignID, message.CustomerID, status, suppression, errorCode,
	); err != nil {
		notifier.logger.Error("campaign bookkeeping failed",
			"campaignId", message.CampaignID, "error", err)
	}
}

// campaignSuppression maps a delivery decision onto the reason the campaign
// records. The reasons are kept apart because they are different decisions and
// an operator reviewing reach needs to tell them apart.
func campaignSuppression(decision commerce.DeliveryDecision) string {
	switch decision.Reason {
	case "deferred":
		// Quiet hours defer rather than refuse. A campaign does not hold a
		// message until morning — it records that this recipient was inside
		// their quiet window, and the operator can send again later.
		return "quiet_hours"
	case "frequency_cap":
		return "frequency_cap"
	case "bot_blocked", "user_deactivated", "not_started":
		return "delivery_blocked"
	case "suppressed":
		return "suppressed"
	default:
		return "no_consent"
	}
}

// applySuppression is the suppression list's veto over a marketing-class
// decision. It runs after the policy rather than inside it because the policy
// is shared with surfaces that have no list to consult, and because a
// suppression is not a preference: it is recorded with its own reason so the
// history says "held back by a suppression" rather than "no consent". A
// transactional message is untouched — a suppressed customer still learns that
// their subscription ends on Thursday.
func applySuppression(decision commerce.DeliveryDecision, candidate notificationCandidate) commerce.DeliveryDecision {
	if decision.Class != commerce.ClassMarketing || !candidate.Suppressed {
		return decision
	}
	// A refusal already on record keeps its own reason; only an allowed or
	// deferred marketing message is overturned.
	if !decision.Allow && decision.DeferUntil.IsZero() {
		return decision
	}
	return commerce.DeliveryDecision{Class: decision.Class, Reason: "suppressed"}
}

// deliverDunning tells customers about failed automatic charges.
//
// It bypasses the quiet-hours and preference machinery the lifecycle alerts go
// through, and deliberately so: this is a payment notice about the customer's
// own subscription, in the same class as a receipt. A customer who is about to
// lose access because a card was declined is not served by holding the message
// until morning, and there is no opt-out for it in the preference model either.
//
// Every attempt is recorded in `notification_deliveries` as a `payment`
// delivery keyed `dunning:<attempt>`, through the same claim every other
// notification takes. That is what bounds it: a failed send is retried on the
// next two passes and then stops, and a failure Telegram says is final —
// blocked, never started — stops at once. It used to be retried every fifteen
// minutes for as long as the attempt existed.
func (notifier *Notifier) deliverDunning(ctx context.Context) {
	notices, err := notifier.store.PendingDunningNotices(ctx, notificationBatch)
	if err != nil {
		notifier.logger.Error("dunning notice lookup failed", "error", err)
		return
	}
	for _, notice := range notices {
		if ctx.Err() != nil || notifier.paused() {
			return
		}
		dedupe := dunningDedupe(notice.AttemptID)
		claimed, err := notifier.store.claimNotification(ctx, notice.CustomerID, "", "payment", dedupe)
		if err != nil {
			notifier.logger.Error("dunning notice claim failed", "attemptId", notice.AttemptID, "error", err)
			continue
		}
		if !claimed {
			continue
		}
		view := dunningAlertView(notifier.notices, localeFrom(notice.Locale), notice.Abandoned)
		sendErr := notifier.sender.Send(ctx, notice.CustomerID, notice.TelegramID, view)
		if sendErr != nil {
			notifier.logger.Warn("dunning notice delivery failed",
				"attemptId", notice.AttemptID, "error", sendErr)
			if _, flood := floodDeferral(sendErr); flood {
				err = notifier.store.finishNotification(ctx, notice.CustomerID, "", "payment", dedupe, sendErr)
			} else if status, code := classifySupportFailure(sendErr); status == "suppressed" {
				err = notifier.store.parkNotification(ctx, notice.CustomerID, "", "payment", dedupe,
					commerce.DeliveryDecision{Reason: code})
			} else {
				err = notifier.store.finishNotification(ctx, notice.CustomerID, "", "payment", dedupe, sendErr)
			}
			if err != nil {
				notifier.logger.Error("dunning notice bookkeeping failed", "attemptId", notice.AttemptID, "error", err)
			}
			continue
		}
		if err := notifier.store.finishNotification(ctx, notice.CustomerID, "", "payment", dedupe, nil); err != nil {
			notifier.logger.Error("dunning notice bookkeeping failed", "attemptId", notice.AttemptID, "error", err)
		}
		if err := notifier.store.MarkDunningNotified(ctx, notice.AttemptID); err != nil {
			notifier.logger.Error("dunning notice bookkeeping failed",
				"attemptId", notice.AttemptID, "error", err)
		}
	}
}

// dunningDedupe is the delivery key of one failed charge's notice.
func dunningDedupe(attemptID string) string { return "dunning:" + attemptID }

// deliverNews announces recently published posts, and returns how many
// announcements the batch held.
func (notifier *Notifier) deliverNews(ctx context.Context) int {
	announcements, err := notifier.store.PendingNewsAnnouncements(ctx, 7*24*time.Hour, notificationBatch)
	if err != nil {
		notifier.logger.Error("news announcement lookup failed", "error", err)
		return 0
	}
	if len(announcements) == 0 {
		return 0
	}
	lookup := notifier.candidateLookup()
	for _, announcement := range announcements {
		if ctx.Err() != nil || notifier.paused() {
			return len(announcements)
		}
		candidate, found, lookupErr := lookup(ctx, announcement.CustomerID)
		if lookupErr != nil {
			notifier.logger.Error("notification candidate lookup failed", "error", lookupErr)
			return len(announcements)
		}
		if !found {
			// The customer stopped being reachable between the two reads. The
			// outcome is recorded rather than skipped: a skipped announcement
			// stays at the head of the next batch, and enough of them stop the
			// queue for everybody else.
			if err := notifier.store.suppressUnreachable(ctx, announcement.CustomerID, "",
				announcement.Category, announcement.PostID, "unreachable"); err != nil {
				notifier.logger.Error("news suppression bookkeeping failed", "error", err)
			}
			continue
		}
		locale := localeFrom(announcement.Locale)
		// News and announcements are installation-wide, so they carry no
		// subscription and stay deduplicated per customer.
		notifier.deliver(ctx, candidate, "", announcement.Category, announcement.PostID, newsAlertView(locale, announcement))
	}
	return len(announcements)
}

// deliver claims, evaluates, and sends one notification. Every outcome is
// durable: sent, deferred to the end of quiet hours, suppressed with a reason,
// or failed with a classified error code.
func (notifier *Notifier) deliver(ctx context.Context, candidate notificationCandidate, subscriptionID, kind, dedupe string, view View) {
	// A kind the operator switched off is not claimed at all, so switching it
	// back on later sends what is still due rather than finding it spent.
	if !notifier.settings.Notifications.enabled(kind) {
		return
	}
	claimed, err := notifier.store.claimNotification(ctx, candidate.UserID, subscriptionID, kind, dedupe)
	if err != nil {
		notifier.logger.Error("notification claim failed", "kind", kind, "error", err)
		return
	}
	if !claimed {
		return
	}
	policy := commerce.DeliveryPolicy{
		KindEnabled:               kindEnabled(kind, candidate),
		MarketingConsent:          candidate.MarketingEnabled,
		QuietHours:                candidate.quietHours(),
		MarketingSentInWindow:     candidate.MarketingSent,
		MarketingFrequencyCap:     notifier.settings.MarketingFrequencyCap,
		FrequencyWindow:           notifier.settings.MarketingWindow,
		MarketingSentInLongWindow: candidate.MarketingSentLong,
		MarketingLongCap:          notifier.settings.MarketingLongCap,
		LongWindow:                notifier.settings.MarketingLongWindow,
		DeliveryStatus:            candidate.DeliveryStatus,
		RetryAfter:                candidate.RetryAfter.Time,
	}
	decision, err := commerce.EvaluateDelivery(notifier.clock().UTC(), kind, policy)
	if err != nil {
		notifier.logger.Error("notification classification failed", "kind", kind, "error", err)
		return
	}
	decision = applySuppression(decision, candidate)
	if err := notifier.store.setNotificationClass(ctx, candidate.UserID, subscriptionID, kind, dedupe, string(decision.Class)); err != nil {
		notifier.logger.Error("notification classification update failed", "kind", kind, "error", err)
		return
	}
	if !decision.Allow {
		if err := notifier.store.parkNotification(ctx, candidate.UserID, subscriptionID, kind, dedupe, decision); err != nil {
			notifier.logger.Error("notification suppression bookkeeping failed", "kind", kind, "error", err)
		}
		return
	}
	sendErr := notifier.sender.Send(ctx, candidate.UserID, candidate.TelegramID, view)
	if err := notifier.store.finishNotification(ctx, candidate.UserID, subscriptionID, kind, dedupe, sendErr); err != nil {
		notifier.logger.Error("notification status update failed", "kind", kind, "error", err)
	}
}

// telegramRecipients resolves every customer the bot can message. The canonical
// Telegram identity is authoritative, and the v0.2 Remnawave mapping is unioned
// in so an installation that upgraded keeps delivering to customers who have not
// opened the bot since.
const telegramRecipients = `WITH recipient AS (
	SELECT i.user_id, (i.provider_subject)::bigint AS telegram_id
	FROM identities i
	WHERE i.provider = 'telegram' AND i.status = 'active'
	UNION
	SELECT r.user_id, r.telegram_id FROM remnawave_users r WHERE r.telegram_id IS NOT NULL
)`

// candidateLookup resolves one customer at a time, remembering what it has
// already resolved so a batch that names the same customer twice costs one
// query. The cache lives for one pass and is dropped with it.
func (notifier *Notifier) candidateLookup() func(ctx context.Context, userID string) (notificationCandidate, bool, error) {
	type resolved struct {
		candidate notificationCandidate
		found     bool
	}
	cache := map[string]resolved{}
	return func(ctx context.Context, userID string) (notificationCandidate, bool, error) {
		if entry, seen := cache[userID]; seen {
			return entry.candidate, entry.found, nil
		}
		candidate, found, err := notifier.store.notificationCandidate(ctx, notifier.marketingWindows(), userID)
		if err != nil {
			return notificationCandidate{}, false, err
		}
		cache[userID] = resolved{candidate: candidate, found: found}
		return candidate, found, nil
	}
}

// notificationCandidate resolves a single customer, or reports that they are
// not reachable through Telegram at all.
func (store *PostgresStore) notificationCandidate(ctx context.Context, windows marketingWindows, userID string) (notificationCandidate, bool, error) {
	candidates, err := store.candidateRows(ctx, windows, "", userID, 1)
	if err != nil || len(candidates) == 0 {
		return notificationCandidate{}, false, err
	}
	return candidates[0], true, nil
}

// notificationCandidates reads one page of reachable customers in identifier
// order, starting after the given identifier. An empty cursor starts at the
// beginning; a page shorter than the limit is the last one.
func (store *PostgresStore) notificationCandidates(ctx context.Context, windows marketingWindows, after string, limit int) ([]notificationCandidate, error) {
	if limit <= 0 {
		limit = notificationBatch
	}
	return store.candidateRows(ctx, windows, after, "", limit)
}

// marketingWindows are the two windows the marketing frequency caps count over.
type marketingWindows struct {
	short, long time.Duration
}

func (notifier *Notifier) marketingWindows() marketingWindows {
	return marketingWindows{short: notifier.settings.MarketingWindow, long: notifier.settings.MarketingLongWindow}
}

func (store *PostgresStore) candidateRows(ctx context.Context, windows marketingWindows, after, only string, limit int) ([]notificationCandidate, error) {
	if windows.short <= 0 {
		windows.short = 7 * 24 * time.Hour
	}
	if windows.long <= 0 {
		windows.long = 30 * 24 * time.Hour
	}
	var cursor, single pgtype.UUID
	if after != "" {
		if err := cursor.Scan(after); err != nil {
			return nil, err
		}
	}
	if only != "" {
		if err := single.Scan(only); err != nil {
			// An identifier that is not a UUID names nobody, which is a fact
			// about the caller's input rather than a database failure.
			return []notificationCandidate{}, nil
		}
	}
	// DISTINCT ON with the matching ORDER BY collapses a customer who is reachable
	// through both the canonical identity and the v0.2 mapping into one row, and
	// the identifier order is what makes the keyset cursor sound.
	rows, err := store.pool.Query(ctx, telegramRecipients+`
		SELECT DISTINCT ON (u.id) u.id::text, recipient.telegram_id, COALESCE(r.remnawave_id, 0),
		CASE WHEN COALESCE(p.locale, 'auto') = 'auto' THEN u.locale ELSE p.locale END,
		COALESCE(p.expiry_notifications, true), COALESCE(p.traffic_notifications, true),
		COALESCE(p.renewal_notifications, true), COALESCE(p.news_notifications, true),
		COALESCE(p.server_notifications, true),
		COALESCE(p.marketing_enabled, false), p.quiet_hours_start, p.quiet_hours_end, u.timezone,
		COALESCE(d.status, 'active'), d.retry_after,
		(SELECT count(*)::integer FROM notification_deliveries n
			WHERE n.user_id = u.id AND n.class = 'marketing' AND n.status = 'sent'
			  AND n.sent_at > now() - $1::interval)
		-- The cap is per customer, not per channel: marketing e-mail counts too.
		+ (SELECT count(*)::integer FROM email_outbox e
			WHERE e.user_id = u.id AND e.class = 'marketing' AND e.status IN ('pending', 'sent')
			  AND e.payload_ciphertext <> '\x'::bytea AND e.created_at > now() - $1::interval),
		(SELECT count(*)::integer FROM notification_deliveries n
			WHERE n.user_id = u.id AND n.class = 'marketing' AND n.status = 'sent'
			  AND n.sent_at > now() - $5::interval)
		+ (SELECT count(*)::integer FROM email_outbox e
			WHERE e.user_id = u.id AND e.class = 'marketing' AND e.status IN ('pending', 'sent')
			  AND e.payload_ciphertext <> '\x'::bytea AND e.created_at > now() - $5::interval),
		EXISTS (SELECT 1 FROM communication_suppressions s WHERE s.user_id = u.id)
		FROM recipient
		JOIN users u ON u.id = recipient.user_id
		LEFT JOIN remnawave_users r ON r.user_id = u.id
		LEFT JOIN bot_preferences p ON p.user_id = u.id
		LEFT JOIN bot_delivery_state d ON d.user_id = u.id
		WHERE u.status = 'active'
		  AND COALESCE(d.status, 'active') NOT IN ('blocked', 'deactivated', 'not_started')
		  AND ($2::uuid IS NULL OR u.id > $2::uuid)
		  AND ($3::uuid IS NULL OR u.id = $3::uuid)
		ORDER BY u.id
		LIMIT $4`, windows.short, cursor, single, limit, windows.long)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := make([]notificationCandidate, 0, limit)
	for rows.Next() {
		var candidate notificationCandidate
		if err := rows.Scan(&candidate.UserID, &candidate.TelegramID, &candidate.RemnawaveID, &candidate.Locale,
			&candidate.ExpiryNotifications, &candidate.TrafficNotifications, &candidate.RenewalNotifications,
			&candidate.NewsNotifications, &candidate.ServerNotifications, &candidate.MarketingEnabled, &candidate.QuietHoursStart,
			&candidate.QuietHoursEnd, &candidate.Timezone, &candidate.DeliveryStatus, &candidate.RetryAfter,
			&candidate.MarketingSent, &candidate.MarketingSentLong, &candidate.Suppressed); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

// reclaimableDelivery is the condition under which a delivery row may be
// claimed again: a deferred message once its quiet window has passed, and a
// failed one only while it still has retries left. It is written against the
// alias `d` so the queries that find work and the claim that takes it agree.
const reclaimableDelivery = `((d.status = 'failed' AND d.failure_count < 3)
	OR (d.status = 'deferred' AND COALESCE(d.deferred_until, now()) <= now()))`

// reclaimableDeliveryAs is reclaimableDelivery written against another alias.
func reclaimableDeliveryAs(alias string) string {
	return strings.ReplaceAll(reclaimableDelivery, "d.", alias+".")
}

// claimNotification reserves one delivery. A deferred message becomes claimable
// again once its quiet window has passed, and a failed one only while it still
// has retries left.
func (store *PostgresStore) claimNotification(ctx context.Context, userID, subscriptionID, kind, dedupe string) (bool, error) {
	result, err := store.pool.Exec(ctx, `INSERT INTO notification_deliveries AS d (user_id, subscription_id, kind, dedupe_key)
		VALUES ($1::uuid, NULLIF($2, '')::uuid, $3, $4)
		ON CONFLICT (user_id, kind, subscription_id, dedupe_key) DO UPDATE
		SET status = 'pending', scheduled_at = now(), deferred_until = NULL
		WHERE `+reclaimableDelivery, userID, subscriptionID, kind, dedupe)
	return err == nil && result.RowsAffected() == 1, err
}

// suppressUnreachable records that a notification was held back because its
// customer could not be reached, so the queue that found it moves past it.
// A row already final is left alone.
func (store *PostgresStore) suppressUnreachable(ctx context.Context, userID, subscriptionID, kind, dedupe, reason string) error {
	claimed, err := store.claimNotification(ctx, userID, subscriptionID, kind, dedupe)
	if err != nil || !claimed {
		return err
	}
	return store.parkNotification(ctx, userID, subscriptionID, kind, dedupe, commerce.DeliveryDecision{Reason: reason})
}

// notificationKey scopes an update to exactly one delivery row. The subscription
// is part of the key so two subscriptions of one customer never collide.
const notificationKey = `WHERE user_id = $1::uuid AND subscription_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
	AND kind = $3 AND dedupe_key = $4`

func (store *PostgresStore) setNotificationClass(ctx context.Context, userID, subscriptionID, kind, dedupe, class string) error {
	_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries SET class = $5 `+notificationKey, userID, subscriptionID, kind, dedupe, class)
	return err
}

// parkNotification records a policy outcome that is not a delivery: either a
// deferral until quiet hours end or a permanent suppression with its reason.
func (store *PostgresStore) parkNotification(ctx context.Context, userID, subscriptionID, kind, dedupe string, decision commerce.DeliveryDecision) error {
	if decision.DeferUntil.IsZero() {
		_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries
			SET status = 'suppressed', error_code = $5 `+notificationKey, userID, subscriptionID, kind, dedupe, decision.Reason)
		return err
	}
	_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries
		SET status = 'deferred', deferred_until = $5, error_code = NULL `+notificationKey, userID, subscriptionID, kind, dedupe, decision.DeferUntil)
	return err
}

func (store *PostgresStore) finishNotification(ctx context.Context, userID, subscriptionID, kind, dedupe string, sendErr error) error {
	if sendErr == nil {
		_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries
			SET status = 'sent', sent_at = now(), error_code = NULL `+notificationKey, userID, subscriptionID, kind, dedupe)
		return err
	}
	if retryAfter, flood := floodDeferral(sendErr); flood {
		// Telegram paused the whole bot. The message waits for the pause to
		// end, like a quiet-hours deferral, and spends none of its retries.
		_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries
			SET status = 'deferred', deferred_until = $5, error_code = 'flood_wait' `+notificationKey,
			userID, subscriptionID, kind, dedupe, retryAfter)
		return err
	}
	code := "telegram_unavailable"
	var classified *DeliveryError
	if errors.As(sendErr, &classified) {
		code = classified.Code
	}
	_, err := store.pool.Exec(ctx, `UPDATE notification_deliveries
		SET status = 'failed', failure_count = failure_count + 1, error_code = $5 `+notificationKey, userID, subscriptionID, kind, dedupe, code)
	return err
}

// maybeSendWinback sends the discount wave a lapsed subscription is in, once
// per wave. The offer is issued before the message is claimed; issuing is
// idempotent, so a message that is not sent leaves an offer the customer still
// gets at checkout rather than a message promising one that does not exist.
func (notifier *Notifier) maybeSendWinback(
	ctx context.Context, candidate notificationCandidate, subscriptionID string,
	entitlement Entitlement, locale Locale, now time.Time,
) {
	if entitlement.PlanKind == "trial" && notifier.settings.TrialWinback.Percent > 0 {
		notifier.maybeSendTrialWinback(ctx, candidate, subscriptionID, entitlement, locale, now)
		return
	}
	if len(notifier.settings.Winback) == 0 || now.Before(entitlement.EndsAt.Add(entitlement.GracePeriod)) {
		return
	}
	wave, due := dueWinbackWave(notifier.settings.Winback, entitlement.EndsAt.Add(entitlement.GracePeriod), now)
	if !due {
		return
	}
	code, expiresAt, err := notifier.store.IssueWinbackOffer(ctx, candidate.UserID, entitlement.ID, wave)
	if err != nil {
		notifier.logger.Warn("winback offer failed", "wave", wave.Number, "error", err)
		return
	}
	dedupe := fmt.Sprintf("winback%d:%s", wave.Number, entitlement.ID)
	notifier.deliver(ctx, candidate, subscriptionID, "recovery", dedupe, winbackView(locale, entitlement, wave, code, expiresAt))
}

// maybeSendTrialWinback offers a discount on a first subscription to a
// customer whose trial ended without a purchase, once per trial. It takes the
// place of the expiry waves for a trial: a trial is converted, not renewed.
func (notifier *Notifier) maybeSendTrialWinback(
	ctx context.Context, candidate notificationCandidate, subscriptionID string,
	entitlement Entitlement, locale Locale, now time.Time,
) {
	wave := notifier.settings.TrialWinback
	if !trialWinbackDue(wave, entitlement.EndsAt, now) {
		return
	}
	paid, err := notifier.store.HasPaidSubscription(ctx, candidate.UserID)
	if err != nil {
		notifier.logger.Warn("trial win-back purchase check failed", "error", err)
		return
	}
	if paid {
		return
	}
	code, expiresAt, err := notifier.store.IssueWinbackOffer(ctx, candidate.UserID, entitlement.ID, wave)
	if err != nil {
		notifier.logger.Warn("trial win-back offer failed", "error", err)
		return
	}
	notifier.deliver(ctx, candidate, subscriptionID, "recovery", "winback-trial:"+entitlement.ID, trialWinbackView(locale, wave, code, expiresAt))
}

// campaignKeyboard turns a template's buttons into one button per row: a URL
// button opens the link, a route button opens that section of the bot.
func campaignKeyboard(buttons []campaignButton) *models.InlineKeyboardMarkup {
	if len(buttons) == 0 {
		return nil
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(buttons))
	for _, button := range buttons {
		if button.URL != "" {
			rows = append(rows, []models.InlineKeyboardButton{{Text: button.Text, URL: button.URL}})
			continue
		}
		rows = append(rows, []models.InlineKeyboardButton{callbackButton(button.Text, button.Route)})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
