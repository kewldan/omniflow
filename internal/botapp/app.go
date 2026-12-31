package botapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	telegram "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/omniflow/omniflow/internal/analytics"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/commercepg"
	databaseutil "github.com/omniflow/omniflow/internal/database"
	"github.com/omniflow/omniflow/internal/engagement"
	"github.com/omniflow/omniflow/internal/installsettings"
	"github.com/omniflow/omniflow/internal/operator"
	"github.com/omniflow/omniflow/internal/platform"
	"github.com/omniflow/omniflow/internal/referralplus"
	"github.com/omniflow/omniflow/internal/remnawave"
	"github.com/omniflow/omniflow/internal/remnawavesync"
	"github.com/omniflow/omniflow/internal/termsgate"
)

const (
	callbackPrefix    = "nav:"
	actionPrefix      = "act:"
	routeHome         = "home"
	routeSubscription = "subscription"
	routeConnect      = "connect"
	routeDevices      = "devices"
	routeSupport      = "support"
	routeSettings     = "settings"
	routeReferral     = "referral"
	routePlans        = "plans"
	routeOrders       = "orders"
	routeWallet       = "wallet"
	routeNews         = "news"
	routeAutoRenew    = "autorenew"
	routeMethods      = "methods"
	routeShop         = "shop"
	routeShopOrders   = "shoporders"
	routeGifts        = "gifts"
	routeOffers       = "offers"
	// v0.5 surfaces.
	routeTopUp         = "topup"
	routeCart          = "cart"
	routeSubscriptions = "subs"
)

// callbackWindow and callbackBudget bound how many interactions one Telegram
// account may drive per minute.
const (
	callbackWindow  = time.Minute
	callbackBudget  = 40
	checkoutBudget  = 6
	promoBudget     = 5
	messageBudget   = 20
	replayRetention = 24 * time.Hour
)

type App struct {
	logger     *slog.Logger
	store      Store
	remnawave  remnawave.Service
	supportURL string
	termsURL   string
	// identity is the bot's own username, which referral links need. It is
	// looked up again if getMe failed at startup.
	identity botIdentity

	// The commerce surface is optional. Without it the bot keeps its v0.2
	// self-service behaviour and the commerce routes report that purchases are
	// not configured.
	customers *PostgresStore
	commerce  *Commerce
	// giftEmail seals an e-mail address a gift is addressed to; nil limits
	// gift recipients to Telegram usernames.
	giftEmail ContactSealer
	limiter   *platform.RateLimiter
	sender    *Sender
	settings  CommerceSettings

	// operators is the Telegram backup/restore surface. It stays nil until an
	// installation names its operator accounts.
	operators *OperatorTools

	// desk answers the operator group's notice buttons; see
	// operator_actions.go. It stays nil until the bot wires it in.
	desk *operatorDeskConfig

	// membership answers channel questions at checkout. It stays nil until the
	// process wires one in, and a nil verifier gates nothing — an installation
	// that requires no channels wanted exactly that.
	membership MembershipVerifier

	// webSignIn issues one-time links into the customer web panel. It stays nil
	// unless the operator enabled the magic-link fallback.
	webSignIn WebSignIn

	// installation reads the settings an operator saves in the panel. It is
	// nil in tests, where every value falls back to the environment.
	installation *installsettings.Reader

	// terms is the gate that holds the menu until the terms are accepted.
	terms *termsgate.Gate

	// analytics records funnel steps and support marks; see analytics.go.
	analytics *analytics.Service

	// partners is the partner programme: applications and the partner's
	// standing. It is built with the commerce surface.
	partners *referralplus.Service

	// games are the daily games, built with the commerce surface: a days
	// prize is granted through the commerce store.
	games *engagement.Service
}

// UseInstallationSettings lets panel-saved settings override the environment
// values the bot was started with, on the next read after a save.
func (app *App) UseInstallationSettings(reader *installsettings.Reader) {
	app.installation = reader
}

// section reads one installation settings section with a short deadline, so a
// slow database never holds up a reply.
func (app *App) section(name string) installsettings.Document {
	if app.installation == nil {
		return installsettings.Document{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return app.installation.Section(ctx, name)
}

// supportLink is where the bot sends a customer who needs a person: the
// branding section's support contact when an operator saved one, otherwise
// APP_SUPPORT_URL.
func (app *App) supportLink() string {
	return app.section("branding").String("supportContact", app.supportURL)
}

// configuredTerms is the public terms page: the branding section's terms
// address when saved, otherwise APP_TERMS_URL.
func (app *App) configuredTerms() string {
	return app.section("branding").String("termsUrl", app.termsURL)
}

func New(logger *slog.Logger, store Store, remnawaveService remnawave.Service, supportURL string) *App {
	return &App{
		logger:     logger,
		store:      store,
		remnawave:  remnawaveService,
		supportURL: strings.TrimSpace(supportURL),
	}
}

// EnableCommerce turns on the v0.4 purchase, lifecycle, support, and
// communication surface.
func (app *App) EnableCommerce(customers *PostgresStore, commerceService *Commerce, limiter *platform.RateLimiter, sender *Sender, settings CommerceSettings) {
	app.customers, app.commerce, app.limiter, app.sender, app.settings = customers, commerceService, limiter, sender, settings
	app.termsURL = strings.TrimSpace(settings.TermsURL)
	app.useTermsGate(termsgate.New(customers.pool))
	app.partners = referralplus.New(customers.pool)
	if commerceService != nil && commerceService.orders != nil {
		app.games = engagement.New(customers.pool, commerceService.orders)
	}
}

func (app *App) SetBotUsername(username string) {
	app.identity.set(username)
}

// allow applies a per-user, per-action Valkey rate limit. A limiter outage fails
// closed for money-moving actions and open for navigation, so a Valkey incident
// degrades browsing instead of allowing unbounded checkout attempts.
func (app *App) allow(ctx context.Context, scope string, telegramID int64, budget int64) bool {
	if app.limiter == nil {
		return true
	}
	allowed, err := app.limiter.Allow(ctx, scope, strconv.FormatInt(telegramID, 10), budget, callbackWindow)
	if err != nil {
		app.logger.Warn("rate limiter unavailable", "scope", scope, "error", err)
		return scope == "bot:nav"
	}
	return allowed
}

// tapClaimWindow is how long one button on one message is held after a tap.
// It covers a double tap — two taps a moment apart, which Telegram delivers as
// two callbacks with two identifiers — without stopping a customer who comes
// back to the same screen later and means it.
const tapClaimWindow = 10 * time.Second

// tapKeyWindow is the span within which taps of the same button on the same
// message share an idempotency key. It is the second line behind the claim: a
// duplicate that slips past it — the limiter restarted, a handler that ran
// longer than the claim — still reaches the order the first tap opened. An
// order that closed unpaid releases the key early; see NextOrderKey.
const tapKeyWindow = 10 * time.Minute

// claimCallback consumes a one-shot token for a consequential callback. A
// redelivered Telegram update or a second tap on the same button resolves to
// false instead of creating a second order, payment, or deletion.
//
// Two claims are taken. The callback's own identifier stops a redelivered
// update for a day. The tap — chat, message, and button — stops a double tap
// for a few seconds: every tap is a new callback with a new identifier, and
// the handlers run concurrently, so a claim on the identifier alone let two
// quick taps both through.
func (app *App) claimCallback(ctx context.Context, query *models.CallbackQuery, chatID int64, messageID int) bool {
	if app.limiter == nil {
		return true
	}
	claimed, err := app.limiter.Once(ctx, "callback", query.ID, replayRetention)
	if err != nil {
		app.logError(ctx, "callback replay protection unavailable", "error", err)
		return false
	}
	if !claimed {
		return false
	}
	claimed, err = app.limiter.Once(ctx, "callback-tap", tapFingerprint(chatID, messageID, query.Data), tapClaimWindow)
	if err != nil {
		app.logError(ctx, "callback double-tap protection unavailable", "error", err)
		return false
	}
	return claimed
}

// tapFingerprint names one button on one message without carrying the
// callback data itself into the limiter's keyspace.
func tapFingerprint(chatID int64, messageID int, data string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", chatID, messageID, data)))
	return hex.EncodeToString(digest[:16])
}

// tapIdempotencyKey is the order idempotency key for a tap: the same button on
// the same message within tapKeyWindow opens the same order, however many
// times it is delivered.
func tapIdempotencyKey(chatID int64, messageID int, data string, now time.Time) string {
	window := now.UTC().Unix() / int64(tapKeyWindow/time.Second)
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s:%d", chatID, messageID, data, window)))
	return "bot-tap-" + hex.EncodeToString(digest[:])
}

// consequentialActions must never run twice for one Telegram callback.
var consequentialActions = map[string]bool{
	"confirm": true, "order-cancel": true, "pm": true, "wallet-toggle": true,
	"pay": true, "order-pm": true, "gift-buy": true, "shop-buy": true,
	"promo-clear": true, "invoice": true, "device-delete": true, "devices-delete": true,
	"revoke": true, "ticket-close": true, "ticket-open": true, "autorenew": true, "csat": true,
	// v0.5 actions that move money, provisioning, or database state.
	"topup-pm": true, "cart-buy": true, "cart-clear": true, "cart-save": true,
	"cart-auto": true, "addon-confirm": true, "reset-buy": true, "sub-revoke": true, "sub-pause": true, "sub-resume": true, "sub-dev-del": true, "sub-devs-del": true, "tpk-buy": true, "devl-buy": true, "sqr-buy": true,
	"renew-funding": true, "renew-lead": true, "method-default": true, "method-remove": true,
	"ops-backup": true, "ops-restore": true, "opms": true, "opm": true,
	"partner-apply": true, "game-play": true, "game-guess": true, "game-ans": true,
}

// legacyActions is the closed set of actions handleAction serves itself, after
// the commerce surface declined them. A button whose action is in neither this
// set nor commerceActions answers "Action was not completed".
var legacyActions = map[string]bool{
	"support": true, "lang": true, "notify": true,
	"device-confirm": true, "devices-confirm": true, "device-delete": true, "devices-delete": true,
	"revoke-confirm": true, "revoke": true,
}

// checkoutBudgetActions are the callbacks that create a provider payment. They
// share the checkout budget with the free-text top-up amount, so a customer
// cannot start payments faster than they could confirm checkouts.
var checkoutBudgetActions = map[string]bool{"confirm": true, "pay": true, "order-pm": true, "opms": true, "opm": true}

func (app *App) Register(client *telegram.Bot) {
	// A username getMe could not supply at startup is looked up again when a
	// referral screen needs it.
	app.identity.useLookup(func(ctx context.Context) (string, error) {
		me, err := client.GetMe(ctx)
		if err != nil || me == nil {
			return "", err
		}
		return me.Username, nil
	})
	// Every registered handler notes the update first, which is what clears a
	// blocked or never-started delivery state once the customer is heard from.
	inbound := app.inboundMiddleware
	// The terms gate holds every menu and button until the customer accepted
	// the terms, when the operator requires it. /start runs its deep link
	// first — a referral or a campaign must not be lost — and gates itself.
	gated := app.termsMiddleware
	client.RegisterHandler(telegram.HandlerTypeMessageText, "start", telegram.MatchTypeCommandStartOnly, app.HandleStart, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "menu", telegram.MatchTypeCommandStartOnly, app.HandleStart, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "settings", telegram.MatchTypeCommandStartOnly, app.HandleSettings, inbound, gated)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "support", telegram.MatchTypeCommandStartOnly, app.HandleSupport, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "plans", telegram.MatchTypeCommandStartOnly, app.HandlePlans, inbound, gated)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "orders", telegram.MatchTypeCommandStartOnly, app.HandleOrders, inbound, gated)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "wallet", telegram.MatchTypeCommandStartOnly, app.HandleWallet, inbound, gated)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "ops", telegram.MatchTypeCommandStartOnly, app.HandleOps, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "login", telegram.MatchTypeCommandStartOnly, app.HandleWebLogin, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "cancel", telegram.MatchTypeCommandStartOnly, app.HandleCancel, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "terms", telegram.MatchTypeCommandStartOnly, app.HandleTerms, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "paysupport", telegram.MatchTypeCommandStartOnly, app.HandlePaySupport, inbound)
	client.RegisterHandler(telegram.HandlerTypeMessageText, "faq", telegram.MatchTypeCommandStartOnly, app.HandleFAQ, inbound)
	client.RegisterHandler(telegram.HandlerTypeCallbackQueryData, callbackPrefix, telegram.MatchTypePrefix, app.HandleCallback, inbound, gated)
	client.RegisterHandler(telegram.HandlerTypeCallbackQueryData, actionPrefix, telegram.MatchTypePrefix, app.HandleCallback, inbound, gated)
	// The operator group's notice buttons: no customer middleware, since the
	// person pressing is an operator in a group, not a customer in a chat.
	client.RegisterHandler(telegram.HandlerTypeCallbackQueryData, operator.ActionPrefix, telegram.MatchTypePrefix, app.HandleOperatorNotice)
}

func (app *App) HandleStart(ctx context.Context, client *telegram.Bot, update *models.Update) {
	message := update.Message
	if message == nil || message.From == nil || message.Chat.Type != models.ChatTypePrivate {
		return
	}
	if !app.allow(ctx, "bot:message", message.From.ID, messageBudget) {
		app.notifyRateLimited(ctx, client, message.Chat.ID, app.locale(ctx, message.From.ID, message.From.LanguageCode))
		return
	}
	locale := app.locale(ctx, message.From.ID, message.From.LanguageCode)
	_, _ = client.SendChatAction(ctx, &telegram.SendChatActionParams{ChatID: message.Chat.ID, Action: models.ChatActionTyping})
	if app.customers != nil {
		// The first name is what a broadcast's {{name}} greets the customer by.
		if err := app.customers.RememberTelegramName(ctx, message.From.ID, message.From.FirstName); err != nil {
			app.logger.Warn("telegram name could not be kept", "error", err)
		}
		// The username is what a gift addressed to @username finds, including
		// one bought before this customer ever started the bot: it is claimed
		// for them by the next delivery pass.
		if app.commerce != nil {
			if _, err := app.commerceContext(ctx, message.From.ID, message.From.LanguageCode, message.From.Username); err != nil {
				app.logger.Warn("telegram username could not be kept", "error", err)
			}
		}
	}
	payload := parseStartPayload(message.Text)
	switch payload.Kind {
	case startPayloadReferral:
		app.attributeReferral(ctx, message.From.ID, message.From.LanguageCode, payload.Value)
	case startPayloadLegacyReferral:
		// A bare `refAbCd1234` is how the previous bot wrote invite links, and
		// it is also a shape a campaign code can have: a code somebody holds
		// as a referral code wins, anything else is tried as a campaign.
		known := false
		if app.customers != nil {
			var err error
			if known, err = app.customers.ReferralCodeKnown(ctx, payload.Value); err != nil {
				app.logger.Warn("referral code lookup failed", "error", err)
			}
		}
		switch {
		case known:
			app.attributeReferral(ctx, message.From.ID, message.From.LanguageCode, payload.Value)
		case app.commerceEnabled() && campaignArgument.MatchString(strings.ToLower(payload.Value)):
			app.attributeCampaign(ctx, client, message.Chat.ID, message.From.ID, message.From.LanguageCode, locale, strings.ToLower(payload.Value))
		}
	case startPayloadCampaign:
		if app.commerceEnabled() {
			app.attributeCampaign(ctx, client, message.Chat.ID, message.From.ID, message.From.LanguageCode, locale, payload.Value)
		}
	case startPayloadLogin:
		// The web sign-in page sends a customer here with `?start=login`. It has
		// to behave exactly like /login, or the button on the website is a dead
		// end that opens the menu.
		app.HandleWebLogin(ctx, client, update)
		return
	case startPayloadPay:
		if app.commerceEnabled() {
			app.handleStartPayment(ctx, client, update, locale, payload.Value)
			return
		}
	case startPayloadTags:
		if app.commerceEnabled() {
			app.recordStartTags(ctx, message.From.ID, message.From.LanguageCode, payload.Value)
		}
	case startPayloadCoupon:
		if app.commerceEnabled() {
			app.handleStartCoupon(ctx, client, update, locale, payload.Value)
			return
		}
	}
	view := app.loadView(ctx, message.From.ID, locale, routeHome)
	if app.termsBlocked(ctx, message.From) {
		view = app.termsGateScreen(ctx, locale)
	} else {
		// The operator's welcome, logo or video, and invite-code prompt come
		// before the menu.
		app.sendWelcome(ctx, client, message.Chat.ID, message.From, locale)
	}
	if _, err := client.SendMessage(ctx, sendParams(message.Chat.ID, view)); err != nil && !harmlessTelegramError(err) {
		app.withCorrelation(update).Error("telegram view send failed", "view", routeHome, "error", err)
	}
	if !app.termsBlocked(ctx, message.From) {
		app.showPinnedOnStart(ctx, message.Chat.ID, message.From, locale)
	}
}

// startPayload is the argument Telegram appends to /start from a deep link.
type startPayload struct {
	Kind  string
	Value string
}

// The deep-link payloads the bot understands. Anything else opens the menu.
const (
	startPayloadReferral = "ref"
	// startPayloadLegacyReferral is a previous bot's invite: the bare code,
	// `ref` and six to eight letters or digits.
	startPayloadLegacyReferral = "legacy_ref"
	startPayloadLogin          = "login"
	startPayloadPay            = "pay"
	// startPayloadCampaign is an advertising campaign: `c_<code>`, or the
	// bare code the way Bedolaga links are written.
	startPayloadCampaign = "campaign"
	// startPayloadCoupon redeems a code from a link: `coupon_<code>`, the
	// form Bedolaga's coupon links use.
	startPayloadCoupon = "coupon"
	// startPayloadTags carries advertising tags: utm_, yclid_, or gclid_.
	startPayloadTags = "tags"
)

// couponArgument is a code a deep link may carry: the characters of a promo,
// gift, or wholesale code and nothing else.
var couponArgument = regexp.MustCompile(`^[A-Za-z0-9_-]{3,57}$`)

// handleStartCoupon redeems the code a `/start coupon_<code>` link carries,
// exactly as typing it into "redeem a code" does, and shows the outcome.
func (app *App) handleStartCoupon(ctx context.Context, client *telegram.Bot, update *models.Update, locale Locale, code string) {
	message := update.Message
	session, err := app.commerceContext(ctx, message.From.ID, message.From.LanguageCode, message.From.Username)
	if err != nil {
		app.withCorrelation(update).Error("customer resolution failed", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.errorView(locale, routeHome)))
		return
	}
	if !accountActive(session.Customer) {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, accountUnavailableView(session.Locale, session.Customer, app.supportLink())))
		return
	}
	view := app.SubmitGiftCode(ctx, session, code)
	if _, err := client.SendMessage(ctx, sendParams(message.Chat.ID, view)); err != nil && !harmlessTelegramError(err) {
		app.withCorrelation(update).Error("telegram view send failed", "view", "coupon", "error", err)
	}
}

// parseStartPayload reads the deep-link argument of a /start command.
//
// Three forms are recognised: `ref_<code>` records referral attribution,
// `login` mints a web sign-in link, and `pay_<orderID>` resumes a Telegram
// Stars payment the customer began in the browser. The order identifier has to
// parse as a UUID so that whatever else a link carries is never used to
// address an order.
func parseStartPayload(messageText string) startPayload {
	parts := strings.Fields(messageText)
	if len(parts) != 2 {
		return startPayload{}
	}
	argument := parts[1]
	switch {
	case argument == "login":
		return startPayload{Kind: startPayloadLogin}
	case strings.HasPrefix(argument, "ref_"):
		if code := strings.TrimPrefix(argument, "ref_"); code != "" {
			return startPayload{Kind: startPayloadReferral, Value: code}
		}
	case strings.HasPrefix(argument, "pay_"):
		if parsed, err := databaseutil.ParseUUIDs([]string{strings.TrimPrefix(argument, "pay_")}); err == nil {
			return startPayload{Kind: startPayloadPay, Value: databaseutil.UUIDStrings(parsed)[0]}
		}
	case strings.HasPrefix(argument, "utm_"), strings.HasPrefix(argument, "yclid_"), strings.HasPrefix(argument, "gclid_"):
		if _, ok := parseStartTags(argument); ok {
			return startPayload{Kind: startPayloadTags, Value: argument}
		}
		return startPayload{}
	case strings.HasPrefix(argument, "coupon_"):
		if code := strings.TrimPrefix(argument, "coupon_"); couponArgument.MatchString(code) {
			return startPayload{Kind: startPayloadCoupon, Value: code}
		}
	case legacyReferralArgument.MatchString(argument):
		return startPayload{Kind: startPayloadLegacyReferral, Value: argument}
	case strings.HasPrefix(argument, "c_"):
		if code := strings.ToLower(strings.TrimPrefix(argument, "c_")); campaignArgument.MatchString(code) {
			return startPayload{Kind: startPayloadCampaign, Value: code}
		}
	case campaignArgument.MatchString(strings.ToLower(argument)):
		return startPayload{Kind: startPayloadCampaign, Value: strings.ToLower(argument)}
	}
	return startPayload{}
}

// handleStartPayment resumes a payment the customer started on the web.
//
// The browser cannot send a Telegram Stars invoice; only the bot can, into the
// chat of the account that owns the order. So the web hands the customer to
// `t.me/<bot>?start=pay_<orderID>`, and this is the other end: for the caller's
// own order that is still open, priced in Stars, with something left to pay and
// no settled payment, the invoice is sent and the order screen follows. In any
// other state only the order screen is shown. An order that is not the
// caller's renders the home screen — "not yours" and "does not exist" must look
// the same from the outside.
func (app *App) handleStartPayment(ctx context.Context, client *telegram.Bot, update *models.Update, locale Locale, orderID string) {
	message := update.Message
	logger := app.withCorrelation(update).With("action", "start-pay")
	session, err := app.commerceContext(ctx, message.From.ID, message.From.LanguageCode, message.From.Username)
	if err != nil {
		logger.Error("customer resolution failed", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.errorView(locale, routeHome)))
		return
	}
	if !accountActive(session.Customer) {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, accountUnavailableView(session.Locale, session.Customer, app.supportLink())))
		return
	}
	order, err := app.customers.Order(ctx, session.Customer.ID, orderID, session.Locale)
	if errors.Is(err, ErrOrderNotFound) {
		view := app.loadView(ctx, message.From.ID, session.Locale, routeHome)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, view))
		return
	}
	if err != nil {
		logger.Error("order lookup failed", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.errorView(session.Locale, routeOrders)))
		return
	}
	if starsInvoiceDue(order, app.commerce.StarsPayable) {
		// The invoice settles against a payment intent, so one is created or
		// resumed first. Both steps are idempotent: a second tap on the link
		// finds the same intent and sends a second copy of the same invoice,
		// and Telegram's pre-checkout probe refuses an order that was paid
		// in between.
		if _, err = app.commerce.StartPayment(ctx, order, "telegram_stars", session.TelegramID, order.PlanName); err != nil {
			logger.Error("Telegram Stars payment could not be resumed", "error", err)
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "error.payment")}))
		} else if err = app.StarsInvoice(ctx, client, session, message.Chat.ID, order.ID); err != nil {
			logger.Error("Telegram Stars invoice failed", "error", err)
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "error.payment")}))
		}
	}
	view := app.orderScreen(ctx, session, order.ID)
	if _, err := client.SendMessage(ctx, sendParams(message.Chat.ID, view)); err != nil && !harmlessTelegramError(err) {
		logger.Error("telegram view send failed", "view", "order", "error", err)
	}
}

// starsInvoiceDue reports whether an order can still be paid with a Telegram
// Stars invoice: open, priced in Stars, with an external amount left, and no
// payment already settled against it.
func starsInvoiceDue(order OrderSummary, payable func(currency string) bool) bool {
	open := order.State == commerce.OrderPending || order.State == commerce.OrderDraft
	starsOrder := order.Currency == "XTR" || (order.Provider == "telegram_stars" && payable != nil && payable(order.Currency))
	return open && starsOrder && order.ExternalMinor > 0 && order.PaymentStatus != "succeeded"
}

// attributeReferral records the immutable inviter/invitee pair. With commerce
// enabled the canonical customer owns the attribution; otherwise the v0.2
// Telegram-keyed path still applies.
func (app *App) attributeReferral(ctx context.Context, telegramID int64, telegramLocale, code string) {
	if app.commerceEnabled() {
		session, err := app.commerceContext(ctx, telegramID, telegramLocale)
		if err == nil {
			if err = app.customers.AttributeReferralForCustomer(ctx, session.Customer.ID, code); err != nil {
				app.logger.Warn("referral attribution failed", "error", err)
			}
			return
		}
		app.logger.Warn("customer resolution failed during referral attribution", "error", err)
	}
	if err := app.store.AttributeReferral(ctx, telegramID, code); err != nil {
		app.logger.Warn("referral attribution failed", "error", err)
	}
}

func (app *App) HandleDefault(ctx context.Context, client *telegram.Bot, update *models.Update) {
	// The default handler is not covered by the middleware registered handlers
	// carry, so it notes the update itself. A my_chat_member update — the
	// customer blocking or restarting the bot — ends here.
	app.noteInbound(ctx, update)
	if update.MyChatMember != nil {
		return
	}
	if update.CallbackQuery != nil {
		app.HandleCallback(ctx, client, update)
		return
	}
	if update.PreCheckoutQuery != nil {
		app.HandlePreCheckout(ctx, client, update.PreCheckoutQuery)
		return
	}
	message := update.Message
	if message == nil || message.From == nil || message.Chat.Type != models.ChatTypePrivate {
		return
	}
	if message.SuccessfulPayment != nil {
		app.HandleSuccessfulPayment(ctx, client, update)
		return
	}
	if strings.HasPrefix(message.Text, "/") {
		app.HandleStart(ctx, client, update)
		return
	}
	if !app.allow(ctx, "bot:message", message.From.ID, messageBudget) {
		app.notifyRateLimited(ctx, client, message.Chat.ID, app.locale(ctx, message.From.ID, message.From.LanguageCode))
		return
	}
	if app.commerceEnabled() {
		if handled := app.handleFlowMessage(ctx, client, update); handled {
			return
		}
	}
	state, err := app.store.Session(ctx, message.From.ID)
	if err != nil {
		app.logError(ctx, "telegram session lookup failed", "error", err)
	}
	if state == "support_message" {
		locale := app.locale(ctx, message.From.ID, message.From.LanguageCode)
		if err := app.store.SubmitSupport(ctx, message.From.ID, message.ID, message.Text); err != nil {
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, supportSubmitErrorView(locale)))
			return
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, supportSubmittedView(locale)))
		return
	}
	// A customer who just received "🛟 Support reply" and types an answer means
	// the conversation, not the main menu. With no flow in progress, plain text
	// continues their most recent live request when it was active recently.
	if app.commerceEnabled() && app.continueRecentTicket(ctx, client, message) {
		return
	}
	app.HandleStart(ctx, client, update)
}

// freeTextWindow bounds how long after the last activity a bare message is
// still read as part of a conversation. A reply typed the day after a support
// push belongs to the thread; "hello" typed a month later does not, and a
// resolved request should not be reopened by it.
const freeTextWindow = 72 * time.Hour

// directReplyWindow bounds how long a bare message is read as the answer to
// something an operator wrote from the customer card. It is longer than
// freeTextWindow because a personal question is often answered days later, and
// there is no request yet that the answer could be looked up in.
const directReplyWindow = 7 * 24 * time.Hour

// freeTextTicket chooses the request a bare message continues: the most
// recently active conversation that can still take a message, provided it was
// active inside the window. A closed or merged request is never chosen, because
// writing into one is refused and the customer did not ask to reopen it.
func freeTextTicket(now time.Time, tickets []Ticket) (Ticket, bool) {
	var chosen Ticket
	found := false
	for _, ticket := range tickets {
		if !ticketAcceptsReply(ticket.Status) {
			continue
		}
		active := ticket.LastMessageAt
		if ticket.UpdatedAt.After(active) {
			active = ticket.UpdatedAt
		}
		if active.IsZero() || now.Sub(active) > freeTextWindow {
			continue
		}
		if !found || active.After(chosenActivity(chosen)) {
			chosen, found = ticket, true
		}
	}
	return chosen, found
}

func chosenActivity(ticket Ticket) time.Time {
	if ticket.UpdatedAt.After(ticket.LastMessageAt) {
		return ticket.UpdatedAt
	}
	return ticket.LastMessageAt
}

// continueRecentTicket appends a bare message to the customer's most recent
// live request and reports whether it did. With no such request, an answer to a
// recent operator message opens one, named after what the operator wrote. It
// declines — leaving the message to the menu — when there is neither, when the
// message carries nothing a ticket can hold, or when the customer cannot be
// resolved.
func (app *App) continueRecentTicket(ctx context.Context, client *telegram.Bot, message *models.Message) bool {
	body := message.Text
	if body == "" {
		body = message.Caption
	}
	attachments, err := collectAttachments(message)
	if err != nil || (strings.TrimSpace(body) == "" && len(attachments) == 0) {
		return false
	}
	session, err := app.commerceContext(ctx, message.From.ID, message.From.LanguageCode, message.From.Username)
	if err != nil {
		app.logger.Warn("customer resolution failed for a free-text message", "error", err)
		return false
	}
	tickets, err := app.customers.Tickets(ctx, session.Customer.ID, 10)
	if err != nil {
		app.logger.Warn("support ticket lookup failed for a free-text message", "error", err)
		return false
	}
	now := time.Now().UTC()
	ticket, found := freeTextTicket(now, tickets)
	if !found {
		question, asked, lookupErr := app.customers.recentDirectMessage(ctx, session.Customer.ID, now.Add(-directReplyWindow))
		if lookupErr != nil {
			app.logger.Warn("direct message lookup failed for a free-text message", "error", lookupErr)
			return false
		}
		if !asked {
			return false
		}
		// No ID: the store continues an open request or creates one.
		ticket = Ticket{Subject: truncateRunes(firstLine(question), 120)}
	}
	resolved, err := app.customers.AppendCustomerMessage(ctx, session.Customer.ID, ticket.ID, ticketSubject(ticket, body), body, message.ID, attachments)
	if _, final := supportSubmitOutcome(session.Locale, err); final {
		// The request changed state between the read and the write. The menu
		// is the honest answer, as it would have been a second earlier.
		return false
	}
	if err != nil {
		app.logError(ctx, "support message could not be stored", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "support.unavailable")}))
		return true
	}
	subject := ticket.Subject
	if strings.TrimSpace(subject) == "" {
		subject = shortID(resolved)
	}
	_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{
		Text:     text(session.Locale, "support.routed", html.EscapeString(truncateRunes(subject, 60))),
		Keyboard: keyboard(row(actionButton(text(session.Locale, "support.open"), "ticket:"+resolved)), row(callbackButton(text(session.Locale, "action.menu"), routeHome))),
	}))
	return true
}

// ticketSubject is the subject a request opened by a bare message gets: what the
// operator wrote when the message answers it, or its own first line.
func ticketSubject(ticket Ticket, body string) string {
	if ticket.ID == "" && strings.TrimSpace(ticket.Subject) != "" {
		return ticket.Subject
	}
	return firstLine(body)
}

// handleFlowMessage completes a multi-step flow — promo entry or a support
// message with attachments. It reports whether it consumed the update.
func (app *App) handleFlowMessage(ctx context.Context, client *telegram.Bot, update *models.Update) bool {
	message := update.Message
	state, flowContext, err := app.customers.SessionState(ctx, message.From.ID)
	if err != nil {
		app.logError(ctx, "bot session lookup failed", "error", err)
		return false
	}
	switch state {
	case "promo_code", "support_reply", "topup_amount", "subscription_label", trafficStateGB,
		"goods_recipient", "goods_promo", "goods_stars_amount", "gift_recipient", "gift_message", "gift_claim", "referral_code":
	default:
		return false
	}
	session, err := app.commerceContext(ctx, message.From.ID, message.From.LanguageCode, message.From.Username)
	if err != nil {
		app.logError(ctx, "customer resolution failed", "error", err)
		return false
	}
	if !accountActive(session.Customer) && state != "support_reply" {
		// The prompt was opened before the account was suspended, or the state
		// outlived it. Only a support message still has somewhere to go.
		_ = app.customers.CancelSession(ctx, session.TelegramID)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, accountUnavailableView(session.Locale, session.Customer, app.supportLink())))
		return true
	}
	switch state {
	case "promo_code":
		app.completePromoEntry(ctx, client, session, message)
	case "support_reply":
		ticketID, _ := flowContext["ticketId"].(string)
		app.completeSupportMessage(ctx, client, session, message, ticketID)
	case "topup_amount":
		if !app.allow(ctx, "bot:checkout", session.TelegramID, checkoutBudget) {
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "menu.rateLimit")}))
			return true
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.completeTopUpAmount(ctx, session, message.Text)))
	case trafficStateGB:
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.completeTrafficEntry(ctx, session, message.Text)))
	case "subscription_label":
		subscriptionID, _ := flowContext["subscriptionId"].(string)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.completeSubscriptionRename(ctx, session, subscriptionID, message.Text)))
	case "goods_recipient":
		productID, _ := flowContext["productId"].(string)
		flow, _ := flowContext["flow"].(string)
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		if flow == "stars" {
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
				app.SubmitStarsRecipient(ctx, session, message.Text)))
			break
		}
		if flow == "steam" {
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
				app.SubmitSteamLogin(ctx, session, message.Text)))
			break
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitShopRecipient(ctx, session, productID, message.Text)))
	case "goods_stars_amount":
		reviewID, _ := flowContext["reviewId"].(string)
		flow, _ := flowContext["flow"].(string)
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		if flow == "steam" {
			_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
				app.SubmitSteamAmount(ctx, session, reviewID, message.Text)))
			break
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitStarsAmount(ctx, session, reviewID, message.Text)))
	case "goods_promo":
		productID, _ := flowContext["productId"].(string)
		recipient, _ := flowContext["recipient"].(string)
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitShopPromo(ctx, session, productID, recipient, message.Text)))
	case "gift_recipient":
		token, _ := flowContext["gift"].(string)
		key, _ := flowContext["key"].(string)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitGiftRecipient(ctx, session, token, key, message.Text)))
	case "gift_message":
		token, _ := flowContext["gift"].(string)
		key, _ := flowContext["key"].(string)
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitGiftMessage(ctx, session, token, key, message.Text, giftRecipientFrom(flowContext, session.Locale))))
	case "referral_code":
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.completeReferralCode(ctx, session, message.Text)))
	case "gift_claim":
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID,
			app.SubmitGiftCode(ctx, session, message.Text)))
	}
	return true
}

func (app *App) completePromoEntry(ctx context.Context, client *telegram.Bot, session commerceContext, message *models.Message) {
	if !app.allow(ctx, "bot:promo", session.TelegramID, promoBudget) {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "promo.rateLimited")}))
		return
	}
	checkout, found, err := app.customers.Checkout(ctx, session.Customer.ID)
	if err != nil || !found {
		_ = app.customers.CancelSession(ctx, session.TelegramID)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "checkout.expired"), Keyboard: keyboard(row(callbackButton(text(session.Locale, "menu.plans"), routePlans)))}))
		return
	}
	updated, err := app.commerce.ApplyPromo(ctx, checkout, message.Text)
	if err != nil {
		app.logError(ctx, "promo validation failed", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "error.generic")}))
		return
	}
	if err = app.customers.CancelSession(ctx, session.TelegramID); err != nil {
		app.logger.Warn("session cleanup failed", "error", err)
	}
	if updated.PromoRejection != "" {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "promo.rejected", text(session.Locale, "promo."+updated.PromoRejection))}))
	} else {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "promo.applied", updated.PromoCode)}))
	}
	_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.checkoutScreen(ctx, session)))
}

func (app *App) completeSupportMessage(ctx context.Context, client *telegram.Bot, session commerceContext, message *models.Message, ticketID string) {
	body := message.Text
	if body == "" {
		body = message.Caption
	}
	attachments, err := collectAttachments(message)
	if err != nil {
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: attachmentErrorText(session.Locale, err)}))
		return
	}
	resolved, err := app.customers.AppendCustomerMessage(ctx, session.Customer.ID, ticketID, firstLine(body), body, message.ID, attachments)
	if view, final := supportSubmitOutcome(session.Locale, err); final {
		// A conversation that can no longer take this message is not going to
		// take the next one either. The compose session ends so the customer's
		// next line goes to the menu — or to a request that can still hear it —
		// rather than back into the same refusal.
		if err := app.customers.CancelSession(ctx, session.TelegramID); err != nil {
			app.logger.Warn("session cleanup failed", "error", err)
		}
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, view))
		return
	}
	switch {
	case errors.Is(err, ErrAttachmentTooBig), errors.Is(err, ErrAttachmentKind):
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: attachmentErrorText(session.Locale, err)}))
		return
	case err != nil:
		app.logError(ctx, "support message could not be stored", "error", err)
		_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "support.unavailable")}))
		return
	}
	if err = app.customers.CancelSession(ctx, session.TelegramID); err != nil {
		app.logger.Warn("session cleanup failed", "error", err)
	}
	_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, View{Text: text(session.Locale, "support.sent"), Keyboard: keyboard(row(actionButton(text(session.Locale, "support.open"), "ticket:"+resolved)))}))
}

// supportSubmitOutcome maps a refusal that ends the compose session onto the
// screen that explains it. It reports false for nil and for errors the customer
// can fix by sending again — a file too large, a storage hiccup.
func supportSubmitOutcome(locale Locale, err error) (View, bool) {
	back := keyboard(row(callbackButton(text(locale, "menu.support"), routeSupport)))
	switch {
	case errors.Is(err, ErrTicketMerged):
		return View{Text: text(locale, "support.merged"), Keyboard: back}, true
	case errors.Is(err, ErrTicketClosed):
		return View{Text: text(locale, "support.closedHint"), Keyboard: back}, true
	case errors.Is(err, ErrTicketNotFound):
		return View{Text: text(locale, "support.notFound"), Keyboard: back}, true
	case supportBlocked(err):
		return View{Text: text(locale, "support.blocked"), Keyboard: keyboard(row(callbackButton(text(locale, "action.menu"), routeHome)))}, true
	default:
		return View{}, false
	}
}

// supportBlocked reports the database refusing a message from a customer an
// operator blocked from support (SQLSTATE OFSB1, raised by a trigger).
func supportBlocked(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "OFSB1"
}

func attachmentErrorText(locale Locale, err error) string {
	switch {
	case errors.Is(err, ErrAttachmentTooBig):
		return text(locale, "support.tooBig")
	case errors.Is(err, ErrAttachmentKind):
		return text(locale, "support.badKind")
	default:
		return text(locale, "support.tooLong")
	}
}

// collectAttachments extracts the Telegram file references a customer attached:
// photos, documents, voice messages, and audio files. Only the reference and
// safe metadata are kept here; the attachment copier stores the bytes later.
func collectAttachments(message *models.Message) ([]Attachment, error) {
	attachments := make([]Attachment, 0, 2)
	if len(message.Photo) > 0 {
		largest := message.Photo[len(message.Photo)-1]
		attachments = append(attachments, Attachment{Kind: "photo", TelegramFileID: largest.FileID, SizeBytes: int64(largest.FileSize)})
	}
	if message.Document != nil {
		attachments = append(attachments, Attachment{
			Kind: "document", TelegramFileID: message.Document.FileID,
			FileName: message.Document.FileName, MimeType: message.Document.MimeType,
			SizeBytes: message.Document.FileSize,
		})
	}
	if message.Voice != nil {
		// A voice message carries no name; its type is Telegram's OGG/Opus.
		mimeType := message.Voice.MimeType
		if mimeType == "" {
			mimeType = "audio/ogg"
		}
		attachments = append(attachments, Attachment{
			Kind: "voice", TelegramFileID: message.Voice.FileID,
			MimeType: mimeType, SizeBytes: message.Voice.FileSize,
		})
	}
	if message.Audio != nil {
		attachments = append(attachments, Attachment{
			Kind: "audio", TelegramFileID: message.Audio.FileID,
			FileName: message.Audio.FileName, MimeType: message.Audio.MimeType,
			SizeBytes: message.Audio.FileSize,
		})
	}
	// Video, round video notes, GIFs, and stickers are still refused: they are
	// large, and nothing an operator needs is in them that a photo or a voice
	// message cannot carry.
	if message.Video != nil || message.VideoNote != nil || message.Animation != nil || message.Sticker != nil {
		return nil, ErrAttachmentKind
	}
	for _, attachment := range attachments {
		if err := attachment.Validate(); err != nil {
			return nil, err
		}
	}
	return attachments, nil
}

func (app *App) notifyRateLimited(ctx context.Context, client *telegram.Bot, chatID int64, locale Locale) {
	if _, err := client.SendMessage(ctx, sendParams(chatID, View{Text: text(locale, "menu.rateLimit")})); err != nil {
		app.logger.Debug("rate-limit notice delivery failed", "error", err)
	}
}

func (app *App) HandleSettings(ctx context.Context, client *telegram.Bot, update *models.Update) {
	app.handleCommandRoute(ctx, client, update, routeSettings)
}

func (app *App) HandleSupport(ctx context.Context, client *telegram.Bot, update *models.Update) {
	app.handleCommandRoute(ctx, client, update, routeSupport)
}

func (app *App) HandlePlans(ctx context.Context, client *telegram.Bot, update *models.Update) {
	app.handleCommandRoute(ctx, client, update, routePlans)
}

func (app *App) HandleOrders(ctx context.Context, client *telegram.Bot, update *models.Update) {
	app.handleCommandRoute(ctx, client, update, routeOrders)
}

func (app *App) HandleWallet(ctx context.Context, client *telegram.Bot, update *models.Update) {
	app.handleCommandRoute(ctx, client, update, routeWallet)
}

func (app *App) HandleCancel(ctx context.Context, client *telegram.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}
	_ = app.store.CancelSession(ctx, update.Message.From.ID)
	app.handleCommandRoute(ctx, client, update, routeHome)
}

func (app *App) handleCommandRoute(ctx context.Context, client *telegram.Bot, update *models.Update, route string) {
	message := update.Message
	if message == nil || message.From == nil || message.Chat.Type != models.ChatTypePrivate {
		return
	}
	locale := app.locale(ctx, message.From.ID, message.From.LanguageCode)
	_, _ = client.SendMessage(ctx, sendParams(message.Chat.ID, app.loadView(ctx, message.From.ID, locale, route)))
}

func (app *App) HandleCallback(ctx context.Context, client *telegram.Bot, update *models.Update) {
	query := update.CallbackQuery
	if query == nil {
		return
	}
	locale := app.locale(ctx, query.From.ID, query.From.LanguageCode)
	if !app.allow(ctx, "bot:nav", query.From.ID, callbackBudget) {
		_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID, Text: text(locale, "menu.rateLimit"), ShowAlert: true})
		return
	}
	if query.Message.Message == nil || query.Message.Message.Chat.Type != models.ChatTypePrivate {
		_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID})
		return
	}
	message := query.Message.Message
	// A tap while a free-text prompt is open is the customer leaving it — every
	// prompt's Cancel button is a callback, and so is any other button they
	// might reach for instead. The open flow is discarded before the tap is
	// handled, so the next ordinary message is not parsed as an amount, a
	// promo code, a gift code, or a name for half an hour. A button that opens
	// a prompt re-creates the state afterwards, so nothing is lost there.
	// A step of a multi-button flow — the gift flow's "just a code" and
	// "without a note" — reads the flow it continues from what was open.
	ctx = app.rememberOpenFlow(ctx, query.From.ID, query.Data)
	if err := app.store.CancelSession(ctx, query.From.ID); err != nil {
		app.logger.Warn("flow state cleanup failed", "error", err)
	}
	if strings.HasPrefix(query.Data, actionPrefix) {
		action := strings.SplitN(strings.TrimPrefix(query.Data, actionPrefix), ":", 2)[0]
		// A consequential action is claimed once per callback, so a redelivered
		// update or a double tap cannot repeat a payment or a deletion.
		if consequentialActions[action] && !app.claimCallback(ctx, query, message.Chat.ID, message.ID) {
			_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID, Text: text(locale, "menu.replay")})
			return
		}
		if checkoutBudgetActions[action] && !app.allow(ctx, "bot:checkout", query.From.ID, checkoutBudget) {
			_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID, Text: text(locale, "menu.rateLimit"), ShowAlert: true})
			return
		}
		_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID})
		app.handleAction(ctx, client, query, message.Chat.ID, message.ID, locale, update)
		return
	}
	_, _ = client.AnswerCallbackQuery(ctx, &telegram.AnswerCallbackQueryParams{CallbackQueryID: query.ID})
	if !strings.HasPrefix(query.Data, callbackPrefix) {
		app.foreignCallback(ctx, client, query, message, locale, update)
		return
	}
	route := strings.TrimPrefix(query.Data, callbackPrefix)
	if !knownRoute(route) {
		route = routeHome
	}
	if _, err := client.EditMessageText(ctx, editParams(message.Chat.ID, message.ID, loadingView(locale))); err != nil {
		app.logger.Debug("telegram loading state edit failed", "error", err)
	}
	view := app.loadView(ctx, query.From.ID, locale, route)
	if _, err := client.EditMessageText(ctx, editParams(message.Chat.ID, message.ID, view)); err != nil && !harmlessTelegramError(err) {
		app.withCorrelation(update).Error("telegram view edit failed", "view", route, "error", err)
	}
}

// foreignCallback answers a button this bot did not draw: one left in the
// chat by the bot that ran here before, whose callback data Omniflow does not
// speak. It is not a failure. The old message keeps a dead keyboard and may
// be a photo, which cannot be edited into a text screen, so its buttons are
// removed and the main menu is sent as a new message.
func (app *App) foreignCallback(
	ctx context.Context, client *telegram.Bot, query *models.CallbackQuery, message *models.Message, locale Locale,
	update *models.Update,
) {
	data := query.Data
	if len(data) > 64 {
		data = data[:64]
	}
	app.withCorrelation(update).Info("button from an earlier bot; showing the main menu", "callback", data)
	if _, err := client.EditMessageReplyMarkup(ctx, &telegram.EditMessageReplyMarkupParams{
		ChatID: message.Chat.ID, MessageID: message.ID,
	}); err != nil {
		app.logger.Debug("old keyboard could not be removed", "error", err)
	}
	view := app.loadView(ctx, query.From.ID, locale, routeHome)
	if _, err := client.SendMessage(ctx, sendParams(message.Chat.ID, view)); err != nil {
		app.withCorrelation(update).Warn("main menu after an earlier bot's button not sent", "error", err)
	}
}

func (app *App) handleAction(ctx context.Context, client *telegram.Bot, query *models.CallbackQuery, chatID int64, messageID int, locale Locale, update *models.Update) {
	parts := strings.Split(strings.TrimPrefix(query.Data, actionPrefix), ":")
	// A suspended or deleted customer keeps the support desk and nothing else;
	// that includes the v0.2 actions below, which rotate links and delete
	// devices.
	if app.commerceEnabled() && !allowedWhileInactive(parts[0]) {
		if session, err := app.commerceContext(ctx, query.From.ID, query.From.LanguageCode); err == nil && !accountActive(session.Customer) {
			app.replaceScreen(ctx, client, chatID, messageID, accountUnavailableView(session.Locale, session.Customer, app.supportLink()), app.withCorrelation(update))
			return
		}
	}
	if handled := app.dispatchCommerceAction(ctx, client, query, chatID, messageID, parts, update); handled {
		return
	}
	var view View
	var err error
	switch parts[0] {
	case "support":
		err = app.store.BeginSupport(ctx, query.From.ID)
		view = supportComposeView(locale)
	case "lang":
		if len(parts) != 2 {
			err = errors.New("missing locale")
			break
		}
		err = app.setLocalePreference(ctx, query.From.ID, query.From.LanguageCode, parts[1])
		locale = app.locale(ctx, query.From.ID, query.From.LanguageCode)
		view = app.loadView(ctx, query.From.ID, locale, routeSettings)
	case "notify":
		if len(parts) != 2 {
			err = errors.New("missing notification kind")
			break
		}
		err = app.toggleNotification(ctx, query.From.ID, query.From.LanguageCode, parts[1])
		view = app.loadView(ctx, query.From.ID, locale, routeSettings)
	case "device-confirm":
		view = deviceDeleteConfirmView(locale, actionIndex(parts), false)
	case "devices-confirm":
		view = deviceDeleteConfirmView(locale, 0, true)
	case "device-delete":
		err = app.deleteDevice(ctx, query.From.ID, actionIndex(parts))
		view = app.loadView(ctx, query.From.ID, locale, routeDevices)
	case "devices-delete":
		var userID int64
		userID, err = app.store.RemnawaveUserID(ctx, query.From.ID)
		if err == nil {
			err = app.remnawave.DeleteAllDevices(ctx, userID)
		}
		view = app.loadView(ctx, query.From.ID, locale, routeDevices)
	case "revoke-confirm":
		view = revokeConfirmView(locale)
	case "revoke":
		var userID int64
		userID, err = app.store.RemnawaveUserID(ctx, query.From.ID)
		if err == nil && !app.settings.Connect.RevokeAllowed() {
			err = remnawavesync.ErrRotationDisabled
		}
		if err == nil {
			err = app.rotateLinkedAccess(ctx, userID)
		}
		var cooldown *remnawavesync.RotationCooldownError
		if errors.As(err, &cooldown) {
			view = View{Text: text(locale, "subs.rotateCooldown", formatDuration(locale, time.Until(cooldown.RetryAt).Round(time.Minute))),
				Keyboard: keyboard(row(callbackButton(text(locale, "action.back"), routeSubscription)))}
			err = nil
			break
		}
		view = app.loadView(ctx, query.From.ID, locale, routeSubscription)
	default:
		// An action this build does not have — a button from an older
		// release, or one crafted by hand — is not a failure of anything:
		// the customer gets the main menu.
		app.withCorrelation(update).Info("unknown bot action; showing the main menu", "action", parts[0])
		view = app.loadView(ctx, query.From.ID, locale, routeHome)
	}
	if err != nil {
		app.logError(ctx, "telegram action failed", "action", parts[0], "error", err)
		view = actionErrorView(locale)
	}
	if _, editErr := client.EditMessageText(ctx, editParams(chatID, messageID, view)); editErr != nil && !harmlessTelegramError(editErr) {
		app.logError(ctx, "telegram action view edit failed", "error", editErr)
	}
}

// setLocalePreference stores the interface language against the canonical
// customer when commerce is enabled, and against the Telegram-linked account
// otherwise.
func (app *App) setLocalePreference(ctx context.Context, telegramID int64, telegramLocale, locale string) error {
	// A language the operator does not offer cannot be chosen, even by a
	// callback crafted by hand.
	if locale != "auto" && !languageOffered(Locale(locale)) {
		return errors.New("that language is not offered")
	}
	if !app.commerceEnabled() {
		return app.store.SetLocale(ctx, telegramID, locale)
	}
	session, err := app.commerceContext(ctx, telegramID, telegramLocale)
	if err != nil {
		return err
	}
	return app.customers.SetCustomerLocale(ctx, session.Customer.ID, locale)
}

func (app *App) toggleNotification(ctx context.Context, telegramID int64, telegramLocale, kind string) error {
	if !app.commerceEnabled() {
		return app.store.ToggleNotification(ctx, telegramID, kind)
	}
	session, err := app.commerceContext(ctx, telegramID, telegramLocale)
	if err != nil {
		return err
	}
	_, err = app.customers.ToggleCustomerNotification(ctx, session.Customer.ID, kind)
	return err
}

func (app *App) deleteDevice(ctx context.Context, telegramID int64, index int) error {
	userID, err := app.store.RemnawaveUserID(ctx, telegramID)
	if err != nil {
		return err
	}
	devices, err := app.remnawave.Devices(ctx, userID)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(devices.Devices) {
		return errors.New("device list changed; refresh and try again")
	}
	return app.remnawave.DeleteDevice(ctx, userID, devices.Devices[index].HWID)
}

func actionIndex(parts []string) int {
	if len(parts) != 2 {
		return -1
	}
	return actionIndexAt(parts, 1)
}

// actionIndexAt reads a device position from a callback, or -1 when there is
// none to read.
func actionIndexAt(parts []string, position int) int {
	if len(parts) <= position {
		return -1
	}
	value, err := strconv.Atoi(parts[position])
	if err != nil {
		return -1
	}
	return value
}

func (app *App) loadView(ctx context.Context, telegramID int64, locale Locale, route string) View {
	if app.commerceEnabled() {
		view := app.loadCustomerView(ctx, telegramID, locale, route)
		if route == routeHome {
			view = app.withTip(view, locale)
		}
		return view
	}
	if commerceOnlyRoute(route) {
		return View{Text: text(locale, "menu.unavail"), Keyboard: keyboard(row(callbackButton(text(locale, "action.back"), routeHome)))}
	}
	if route == routeSupport {
		return supportView(locale, app.supportLink())
	}
	return app.loadRemnawaveView(ctx, telegramID, locale, app.zone(ctx, telegramID), route, MenuState{})
}

// loadCustomerView renders a screen for an installation with commerce enabled.
// The canonical customer is resolved first, so purchase, order, wallet, support,
// and news screens work before Remnawave has ever provisioned a VPN user.
func (app *App) loadCustomerView(ctx context.Context, telegramID int64, locale Locale, route string) View {
	session, err := app.commerceContext(ctx, telegramID, string(locale))
	if err != nil {
		app.logError(ctx, "customer resolution failed", "error", err)
		return app.errorView(locale, route)
	}
	// A suspended or deleted customer keeps the support desk and nothing else.
	if !accountActive(session.Customer) && !allowedWhileInactive(route) {
		return accountUnavailableView(session.Locale, session.Customer, app.supportLink())
	}
	if route == routeSettings {
		return app.settingsScreen(ctx, session)
	}
	if view, handled := app.loadCommerceView(ctx, session, route); handled {
		return view
	}
	if route == routeConnect {
		subscription, subscriptionErr := app.subscriptionFor(ctx, session)
		if subscriptionErr != nil {
			app.logError(ctx, "Remnawave subscription lookup failed", "error", subscriptionErr)
			return app.errorView(session.Locale, routeConnect)
		}
		return app.connectPlatformsScreen(ctx, session.Locale, subscription)
	}
	if route == routeReferral {
		// The referral code belongs to the customer, not to the VPN user: a
		// customer who has not bought anything yet can still invite a friend,
		// and the friend's first purchase is what the programme rewards.
		return app.referralScreen(ctx, session)
	}
	menu := app.menuState(ctx, session.Customer.ID, session.Locale)
	if session.Customer.RemnawaveID <= 0 {
		// The Remnawave link is made lazily and only by exact Telegram ID: an
		// upgraded or imported installation carries VPN users that know the
		// Telegram account but have no mapping row yet. Without this lookup
		// such a customer was told they had no subscription and offered a
		// purchase, while their access was live in Remnawave all along.
		linked, found := app.linkRemnawaveByTelegramID(ctx, session)
		if !found {
			return app.noSubscriptionView(ctx, session, route, menu)
		}
		session.Customer.RemnawaveID = linked
	}
	return app.loadRemnawaveView(ctx, telegramID, session.Locale, session.Zone, route, menu)
}

// linkRemnawaveByTelegramID looks for a Remnawave user carrying the customer's
// Telegram ID and links it. It reports whether one was found and linked; any
// failure counts as not found, so the customer sees the purchase surface rather
// than an error, and the next screen tries again.
func (app *App) linkRemnawaveByTelegramID(ctx context.Context, session commerceContext) (int64, bool) {
	user, err := app.remnawave.UserByTelegramID(ctx, session.TelegramID)
	if errors.Is(err, remnawave.ErrNotFound) {
		return 0, false
	}
	if err != nil {
		app.logger.Warn("Remnawave Telegram identity lookup failed", "error", err)
		return 0, false
	}
	if user.ID <= 0 {
		return 0, false
	}
	if err := app.customers.LinkRemnawaveUser(ctx, session.Customer.ID, session.TelegramID, user.ID); err != nil {
		app.logError(ctx, "Telegram identity link failed", "error", err)
		return 0, false
	}
	app.logger.Info("Remnawave user linked by Telegram ID", "customer_id", session.Customer.ID)
	return user.ID, true
}

// referralScreen renders the customer's invite code and invited count from
// the customer record, which exists before any VPN user does.
func (app *App) referralScreen(ctx context.Context, session commerceContext) View {
	summary, err := app.customers.ReferralSummary(ctx, session.Customer.ID)
	if err != nil {
		app.logError(ctx, "referral lookup failed", "error", err)
		return app.errorView(session.Locale, routeReferral)
	}
	return app.withReferralExtras(referralSummaryView(session.Locale, app.identity.get(ctx), summary),
		session.Locale, app.gamesEnabled(ctx))
}

// noSubscriptionView is what a customer sees before their first purchase: the
// full purchase surface, not a dead end.
func (app *App) noSubscriptionView(ctx context.Context, session commerceContext, route string, menu MenuState) View {
	entitlement, err := app.customers.Entitlement(ctx, session.Customer.ID, session.Locale, app.settings.Currency)
	if err != nil {
		app.logError(ctx, "entitlement lookup failed", "error", err)
		return app.errorView(session.Locale, route)
	}
	notice := text(session.Locale, "life.none")
	if entitlement.Found {
		phase := commerce.EvaluatePhase(time.Now().UTC(), commerce.Subscription{Status: entitlement.Status, EndsAt: entitlement.EndsAt, GracePeriod: entitlement.GracePeriod})
		if explanation := lifecycleNotice(session.Locale, session.Zone, phase, entitlement); explanation != "" {
			notice = explanation
		}
	}
	return View{
		Text:       "🌊 <b>Omniflow</b>\n\n" + notice,
		Keyboard:   commerceMainKeyboard(session.Locale, menu),
		RetryRoute: routeHome,
	}
}

func (app *App) loadRemnawaveView(ctx context.Context, telegramID int64, locale Locale, zone *time.Location, route string, menu MenuState) View {
	userID, err := app.store.RemnawaveUserID(ctx, telegramID)
	if errors.Is(err, ErrNotLinked) {
		user, lookupErr := app.remnawave.UserByTelegramID(ctx, telegramID)
		if errors.Is(lookupErr, remnawave.ErrNotFound) {
			return notLinkedView(locale, app.supportLink())
		}
		if lookupErr != nil {
			app.logError(ctx, "Remnawave Telegram identity lookup failed", "error", lookupErr)
			return errorView(locale, route)
		}
		userID, err = app.store.Link(ctx, telegramID, user.ID)
		if err != nil {
			app.logError(ctx, "Telegram identity link failed", "error", err)
			return errorView(locale, route)
		}
	}
	if err != nil {
		app.logError(ctx, "telegram identity lookup failed", "error", err)
		return errorView(locale, route)
	}

	switch route {
	case routeSettings:
		preferences, preferenceErr := app.store.Preferences(ctx, telegramID)
		if preferenceErr != nil {
			return errorView(locale, route)
		}
		return settingsView(locale, preferences)
	case routeReferral:
		code, count, referralErr := app.store.Referral(ctx, telegramID)
		if referralErr != nil {
			return errorView(locale, route)
		}
		return referralView(locale, app.identity.get(ctx), code, count)
	case routeSubscription, routeConnect:
		subscription, err := app.remnawave.Subscription(ctx, userID)
		if err != nil {
			app.logError(ctx, "Remnawave subscription lookup failed", "error", err)
			return errorView(locale, route)
		}
		if route == routeConnect {
			return connectView(locale, subscription)
		}
		return subscriptionView(locale, zone, subscription)
	case routeDevices:
		user, err := app.remnawave.User(ctx, userID)
		if err != nil {
			app.logError(ctx, "Remnawave user lookup failed", "error", err)
			return errorView(locale, route)
		}
		devices, err := app.remnawave.Devices(ctx, userID)
		if err != nil {
			app.logError(ctx, "Remnawave device lookup failed", "error", err)
			return errorView(locale, route)
		}
		return devicesView(locale, zone, devices, user.HWIDDeviceLimit)
	default:
		user, err := app.remnawave.User(ctx, userID)
		if err != nil {
			app.logError(ctx, "Remnawave user lookup failed", "error", err)
			return errorView(locale, routeHome)
		}
		return homeMenuView(locale, zone, user, menu, app.lifecycleNoticeFor(ctx, telegramID, locale, user))
	}
}

// lifecycleNoticeFor explains a grace period, a limited state, or a stalled
// provisioning run on the account screen. It is empty when the subscription is
// simply healthy.
func (app *App) lifecycleNoticeFor(ctx context.Context, telegramID int64, locale Locale, user remnawave.User) string {
	if !app.commerceEnabled() {
		return ""
	}
	session, err := app.commerceContext(ctx, telegramID, string(locale))
	if err != nil {
		return ""
	}
	entitlement, err := app.customers.Entitlement(ctx, session.Customer.ID, locale, app.settings.Currency)
	if err != nil || !entitlement.Found {
		return ""
	}
	phase := commerce.EvaluatePhase(time.Now().UTC(), commerce.Subscription{
		Status: entitlement.Status, EndsAt: entitlement.EndsAt, GracePeriod: entitlement.GracePeriod,
		TrafficUsedBytes: user.Traffic.UsedBytes, TrafficLimitBytes: user.TrafficLimitBytes,
	})
	return lifecycleNotice(locale, session.Zone, phase, entitlement)
}

// commerceOnlyRoute reports whether a route needs the commerce surface. Without
// it the bot explains that purchases are not configured rather than failing.
func commerceOnlyRoute(route string) bool {
	switch route {
	case routePlans, routeOrders, routeWallet, routeNews, routeAutoRenew, routeMethods, routeShop, routeShopOrders, routeGifts, routeOffers, routeTopUp, routeCart, routeSubscriptions, routeStars, routeSteam:
		return true
	default:
		return false
	}
}

func knownRoute(route string) bool {
	switch route {
	case routeHome, routeSubscription, routeConnect, routeDevices, routeSupport, routeSettings, routeReferral,
		routePlans, routeOrders, routeWallet, routeNews, routeAutoRenew, routeMethods, routeShop, routeShopOrders, routeGifts, routeOffers,
		routeTopUp, routeCart, routeSubscriptions, routeStars, routeSteam:
		return true
	default:
		return false
	}
}

// customerZone is the zone a customer reads dates in.
func (app *App) customerZone(ctx context.Context, stored string) *time.Location {
	return readingZone(ctx, app.installation, stored)
}

// zone is locale's counterpart for the timezone of a Telegram account.
func (app *App) zone(ctx context.Context, telegramID int64) *time.Location {
	if app.commerceEnabled() {
		if session, err := app.commerceContext(ctx, telegramID, ""); err == nil {
			return session.Zone
		}
	}
	return readingZone(ctx, app.installation, "")
}

func (app *App) locale(ctx context.Context, telegramID int64, telegramLocale string) Locale {
	if app.commerceEnabled() {
		if session, err := app.commerceContext(ctx, telegramID, telegramLocale); err == nil {
			return session.Locale
		}
	}
	preferences, err := app.store.Preferences(ctx, telegramID)
	if err == nil && preferences.Locale != "" && preferences.Locale != "auto" {
		return localeFrom(preferences.Locale)
	}
	return localeFrom(telegramLocale)
}

func referralURL(username, code string) string {
	if username == "" || code == "" {
		return ""
	}
	return fmt.Sprintf("https://t.me/%s?start=%s", url.PathEscape(username), url.QueryEscape("ref_"+code))
}

// sendParams builds one outbound message.
//
// The text passes through fitText, so a screen that outgrew Telegram's 4096
// characters arrives shortened rather than being refused whole.
//
// The keyboard is assigned only when there is one, and that conditional is the
// whole point of it. `ReplyMarkup` is an `any`, so a nil `*InlineKeyboardMarkup`
// assigned to it is a non-nil interface holding a nil pointer, which marshals to
// `"reply_markup": null` — and Telegram answers `Bad Request: object expected as
// reply markup` and drops the message.
//
// Every message the bot sends without a keyboard went out that way: the web
// sign-in link, all four of its notices, the rate-limit and promo replies, the
// support hints, and the operator's test notification. None of them were ever
// delivered, on any installation, and the failure was invisible because these
// are precisely the sends whose error was discarded.
func sendParams(chatID int64, view View) *telegram.SendMessageParams {
	params := &telegram.SendMessageParams{
		ChatID:             chatID,
		Text:               fitText(view.Text),
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: linkPreview(view),
	}
	if view.Keyboard != nil {
		params.ReplyMarkup = view.Keyboard
	}
	return params
}

// editParams rewrites a message in place, with the same nil-keyboard rule as
// sendParams: an edit that sent `"reply_markup": null` would be refused rather
// than clearing the keyboard.
func editParams(chatID int64, messageID int, view View) *telegram.EditMessageTextParams {
	params := &telegram.EditMessageTextParams{
		ChatID:             chatID,
		MessageID:          messageID,
		Text:               fitText(view.Text),
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: linkPreview(view),
	}
	if view.Keyboard != nil {
		params.ReplyMarkup = view.Keyboard
	}
	return params
}

// linkPreview disables link previews, except for a view that names its own
// https picture to show large above the text.
func linkPreview(view View) *models.LinkPreviewOptions {
	if strings.HasPrefix(view.Preview, "https://") {
		preview, yes := view.Preview, true
		return &models.LinkPreviewOptions{URL: &preview, PreferLargeMedia: &yes, ShowAboveText: &yes}
	}
	disabled := true
	return &models.LinkPreviewOptions{IsDisabled: &disabled}
}

// campaignArgument is what a /start campaign code may look like.
var campaignArgument = regexp.MustCompile(`^[a-z0-9_]{2,40}$`)

// legacyReferralArgument is the code a Bedolaga invite link carried bare:
// `ref` and eight letters or digits, or `ref` and six digits.
var legacyReferralArgument = regexp.MustCompile(`^ref[A-Za-z0-9]{6,8}$`)

// attributeCampaign credits an advertising campaign with a new customer and
// tells them about a sign-up bonus, when the campaign grants one. An unknown
// code, or a customer the campaign did not bring, changes nothing.
func (app *App) attributeCampaign(
	ctx context.Context, client *telegram.Bot, chatID, telegramID int64, telegramLocale string, locale Locale, code string,
) {
	session, err := app.commerceContext(ctx, telegramID, telegramLocale)
	if err != nil {
		app.logger.Warn("customer resolution failed during campaign attribution", "error", err)
		return
	}
	result, err := app.commerce.orders.AttributeCampaign(ctx, session.Customer.ID, code)
	if err != nil && !errors.Is(err, commercepg.ErrCampaignUnknown) {
		app.logger.Warn("campaign attribution failed", "error", err)
		return
	}
	switch result.BonusKind {
	case "wallet":
		_, _ = client.SendMessage(ctx, sendParams(chatID, View{Text: text(locale, "campaign.bonusWallet", formatMoney(result.BonusValue, result.Currency))}))
	case "days":
		_, _ = client.SendMessage(ctx, sendParams(chatID, View{Text: text(locale, "campaign.bonusDays", result.BonusValue)}))
	case "trial":
		_, _ = client.SendMessage(ctx, sendParams(chatID, View{Text: text(locale, "campaign.bonusTrial", result.BonusValue)}))
	case "plan":
		_, _ = client.SendMessage(ctx, sendParams(chatID, View{Text: text(locale, "campaign.bonusPlan", result.BonusValue)}))
	}
}
