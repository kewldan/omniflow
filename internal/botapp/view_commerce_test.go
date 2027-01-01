package botapp

import (
	"errors"
	"strings"
	"testing"
	"time"

	telegram "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/omniflow/omniflow/internal/accountcheckout"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/remnawave"
)

func TestCatalogEveryMessageHasBothLanguages(t *testing.T) {
	t.Parallel()
	for key, message := range catalog {
		if strings.TrimSpace(message.ru) == "" || strings.TrimSpace(message.en) == "" {
			t.Fatalf("message %q is missing a Russian or English translation", key)
		}
		if strings.Count(message.ru, "%") != strings.Count(message.en, "%") {
			t.Fatalf("message %q has mismatched format placeholders", key)
		}
	}
}

func TestPlansViewComparesPeriodTrafficDevicesAndPrice(t *testing.T) {
	t.Parallel()
	traffic := int64(100 * 1024 * 1024 * 1024)
	devices := int32(3)
	view := plansView(LocaleEnglish, []Plan{{
		PlanVersionID: "11111111-1111-1111-1111-111111111111",
		Name:          "Pro <plan>", Kind: "one_time", Duration: 30 * 24 * time.Hour,
		TrafficAllowanceBytes: &traffic, DeviceLimit: &devices,
		Currency: "RUB", AmountMinor: 49900,
	}}, "RUB", false)
	for _, fragment := range []string{"1 month", "100.0 GiB", "3", "499 ₽", "Pro &lt;plan&gt;"} {
		if !strings.Contains(view.Text, fragment) {
			t.Fatalf("plan comparison is missing %q: %s", fragment, view.Text)
		}
	}
	if strings.Contains(view.Text, "Pro <plan>") {
		t.Fatalf("plan name was not escaped: %s", view.Text)
	}
}

// A plan sold for several periods lists every one with its price, on the
// catalogue and on the plan, and its button names the lowest price.
func TestPlansViewListsEveryPeriodOfAPlan(t *testing.T) {
	t.Parallel()
	standard := Plan{
		PlanVersionID: "11111111-1111-1111-1111-111111111111", Name: "Стандартный", Kind: "one_time",
		Duration: 30 * 24 * time.Hour, Currency: "RUB", AmountMinor: 22900,
		Periods: []accountcheckout.PeriodChoice{
			{Days: 7, AmountMinor: 6900}, {Days: 90, AmountMinor: 49900, Highlighted: true}, {Days: 180, AmountMinor: 94900},
		},
	}
	trial := Plan{
		PlanVersionID: "22222222-2222-2222-2222-222222222222", Name: "Пробный период", Kind: "trial",
		Duration: 3 * 24 * time.Hour, Currency: "RUB",
	}
	list := "• 7 дней — 69 ₽\n• 1 месяц — 229 ₽\n• 3 месяца — 499 ₽ 🔥 лучшая цена\n• 6 месяцев — 949 ₽"
	catalogue := plansView(LocaleRussian, []Plan{trial, standard}, "RUB", false)
	for _, fragment := range []string{list, "Срок вы выберете перед оплатой", "<b>Пробный период</b> 🎁\n"} {
		if !strings.Contains(catalogue.Text, fragment) {
			t.Fatalf("the catalogue is missing %q: %s", fragment, catalogue.Text)
		}
	}
	if label := catalogue.Keyboard.InlineKeyboard[1][0].Text; label != "Стандартный · от 69 ₽" {
		t.Fatalf("plan button = %q, want the lowest price", label)
	}
	if detail := planView(LocaleRussian, standard, Entitlement{}, "", "", false); !strings.Contains(detail.Text, list) {
		t.Fatalf("the plan is missing its periods: %s", detail.Text)
	}
}

func TestPlansViewEmptyStateNamesTheCurrency(t *testing.T) {
	t.Parallel()
	view := plansView(LocaleRussian, nil, "USD", false)
	if !strings.Contains(view.Text, "USD") {
		t.Fatalf("empty catalog must name the currency: %s", view.Text)
	}
}

func TestPlanActionsFollowThePlanPolicy(t *testing.T) {
	t.Parallel()
	plan := Plan{PlanID: "pro", PlanVersionID: "pro-v2", AmountMinor: 900, UpgradePolicy: "forbid", DowngradePolicy: "forbid"}
	active := Entitlement{Found: true, PlanID: "basic", PlanVersionID: "basic-v1", AmountMinor: 500, Status: "active", EndsAt: time.Now().Add(time.Hour)}
	if actions := planActions(LocaleEnglish, plan, active, "", false); len(actions) != 0 {
		t.Fatalf("a plan forbidding both changes must offer nothing: %+v", actions)
	}
	plan.UpgradePolicy = "extend"
	actions := planActions(LocaleEnglish, plan, active, "", false)
	if len(actions) != 1 || actions[0].operation != "upgrade" {
		t.Fatalf("only the permitted change must be offered: %+v", actions)
	}
	// The customer is on version 1 of the plan and version 2 is what the
	// catalogue now shows: still the same plan, still an extension.
	same := Entitlement{Found: true, PlanID: "pro", PlanVersionID: "pro-v1", AmountMinor: 900, Status: "active", EndsAt: time.Now().Add(time.Hour)}
	if actions = planActions(LocaleEnglish, plan, same, "", false); len(actions) != 1 || actions[0].operation != "extension" {
		t.Fatalf("the current plan must offer an extension: %+v", actions)
	}
	trial := Plan{Kind: "trial"}
	if actions = planActions(LocaleEnglish, trial, Entitlement{}, "trial_already_used", false); len(actions) != 0 {
		t.Fatalf("an ineligible trial must not be purchasable: %+v", actions)
	}
}

func TestCheckoutViewShowsTheFullBreakdown(t *testing.T) {
	t.Parallel()
	session := CheckoutSession{PlanVersionID: "a", Operation: "purchase", Provider: "yookassa", ApplyWallet: true}
	quote := commerce.CheckoutQuote{
		Subtotal:      commerce.Money{Amount: 49900, Currency: "RUB"},
		DiscountMinor: 5000, WalletBalanceMinor: 10000, WalletAppliedMinor: 10000, ExternalMinor: 34900,
		PromoCode: "WELCOME",
	}
	view := checkoutView(LocaleEnglish, Plan{Name: "Pro", Duration: 30 * 24 * time.Hour}, session, quote, false)
	screen := view.Text + " | " + buttonLabels(view)
	for _, fragment := range []string{"499 ₽", "50 ₽", "100 ₽", "349 ₽", "YooKassa", "WELCOME", "Use wallet"} {
		if !strings.Contains(screen, fragment) {
			t.Fatalf("checkout summary is missing %q: %s", fragment, screen)
		}
	}
}

func TestCheckoutViewShowsAProratedPlanChangeCredit(t *testing.T) {
	t.Parallel()
	session := CheckoutSession{PlanVersionID: "a", Operation: "downgrade", Provider: "yookassa", ApplyWallet: true}
	quote := commerce.CheckoutQuote{
		Subtotal:    commerce.Money{Amount: 10000, Currency: "RUB"},
		CreditMinor: 15000, CreditRemainingSeconds: 15 * 24 * 3600, CreditAppliedMinor: 10000, CreditToWalletMinor: 5000,
	}
	view := checkoutView(LocaleEnglish, Plan{Name: "Lite", Duration: 30 * 24 * time.Hour}, session, quote, false)
	for _, fragment := range []string{"Unused time on your current plan (15 days): <b>−100 ₽</b>", "Back to your wallet: <b>50 ₽</b>"} {
		if !strings.Contains(view.Text, fragment) {
			t.Fatalf("checkout summary is missing %q: %s", fragment, view.Text)
		}
	}
}

func TestCheckoutViewExplainsARejectedPromoCode(t *testing.T) {
	t.Parallel()
	quote := commerce.CheckoutQuote{Subtotal: commerce.Money{Amount: 1000, Currency: "RUB"}, ExternalMinor: 1000, PromoRejection: "promo_exhausted"}
	view := checkoutView(LocaleEnglish, Plan{Name: "Pro", Duration: 24 * time.Hour}, CheckoutSession{}, quote, false)
	if !strings.Contains(view.Text, "redemption limit") {
		t.Fatalf("a refused promo code must explain itself: %s", view.Text)
	}
}

func TestOrderStatusViewCoversEveryPhase(t *testing.T) {
	t.Parallel()
	base := OrderSummary{ID: "abcdef12-0000-0000-0000-000000000000", Currency: "RUB", ExternalMinor: 34900, RefundedMinor: 34900, PlanName: "Pro"}
	for phase, fragment := range map[commerce.PaymentPhase]string{
		commerce.PaymentPhaseAwaitingAction: "Waiting for payment",
		commerce.PaymentPhaseSucceeded:      "Payment received",
		commerce.PaymentPhaseProvisioning:   "Activating your subscription",
		commerce.PaymentPhaseCompleted:      "All set",
		commerce.PaymentPhaseFailed:         "did not go through",
		commerce.PaymentPhaseCancelled:      "Order cancelled",
		commerce.PaymentPhaseExpired:        "Payment window closed",
		commerce.PaymentPhaseRefunded:       "Refunded",
	} {
		order := base
		order.Phase = phase
		view := orderStatusView(LocaleEnglish, time.UTC, order, nil)
		if !strings.Contains(view.Text, fragment) {
			t.Fatalf("phase %q is missing %q: %s", phase, fragment, view.Text)
		}
		if len(view.Keyboard.InlineKeyboard) == 0 {
			t.Fatalf("phase %q left the customer without an action", phase)
		}
	}
}

func TestOrderStatusViewMentionsDelayedConfirmation(t *testing.T) {
	t.Parallel()
	order := OrderSummary{ID: "abcdef12-0000-0000-0000-000000000000", Currency: "RUB", ExternalMinor: 100, Phase: commerce.PaymentPhasePending}
	view := orderStatusView(LocaleEnglish, time.UTC, order, nil)
	if !strings.Contains(view.Text, "can take a few minutes") {
		t.Fatalf("a pending payment must explain delayed confirmation: %s", view.Text)
	}
}

func TestConnectViewOffersDeepLinksAndAManualFallback(t *testing.T) {
	t.Parallel()
	subscription := remnawave.Subscription{Found: true, SubscriptionURL: "https://sub.example/secret"}
	view := connectPlatformView(
		LocaleEnglish, "ios", subscription, "iOS",
		[]commerce.ClientApp{
			{Name: "Happ", Scheme: "happ://add/", DownloadURL: "https://apps.example.test/happ"},
			{Name: "Streisand", Scheme: "streisand://import/"},
		},
		[]commerce.ConnectPlatform{{Slug: "ios", Label: "iOS"}}, connectOptions{},
	)
	copyButtons := 0
	for _, buttonRow := range view.Keyboard.InlineKeyboard {
		for _, button := range buttonRow {
			if button.CopyText != nil {
				copyButtons++
			}
			if button.URL != "" && !strings.HasPrefix(button.URL, "http") {
				t.Fatalf("Telegram only accepts http(s) button links: %q", button.URL)
			}
		}
	}
	if copyButtons < 2 {
		t.Fatalf("expected app deep links plus a manual-copy fallback, got %d copy actions", copyButtons)
	}
}

func TestConnectViewOffersServedInstallersAndStoreLinks(t *testing.T) {
	t.Parallel()
	subscription := remnawave.Subscription{Found: true, SubscriptionURL: "https://sub.example/secret"}
	apps := []commerce.ClientApp{{
		Name: "Happ", Scheme: "happ://add/",
		Downloads: []commerce.ClientDownload{
			{Kind: "file", Label: "APK", Version: "4.11.2", URL: "/v1/downloads/d1/Happ.apk"},
			{Kind: "store", Label: "Google Play", URL: "https://play.google.com/store/apps/details?id=com.happproxy"},
		},
	}}
	platforms := []commerce.ConnectPlatform{{Slug: "android", Label: "Android"}}

	view := connectPlatformView(LocaleRussian, "android", subscription, "Android", apps, platforms,
		connectOptions{PublicURL: "https://panel.example/"})
	labels := buttonLabels(view)
	if !strings.Contains(labels, "⬇️ Happ 4.11.2 · APK") || !strings.Contains(labels, "🛍 Happ · Google Play") {
		t.Fatalf("both the served file and the store link must be offered: %s", labels)
	}
	found := false
	for _, buttonRow := range view.Keyboard.InlineKeyboard {
		for _, button := range buttonRow {
			if button.URL == "https://panel.example/v1/downloads/d1/Happ.apk" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("a served file must open on the panel's own https address")
	}
	if !strings.Contains(view.Text, "без VPN") {
		t.Fatalf("the customer must be told why the file buttons exist: %s", view.Text)
	}

	// Without an https address a Telegram button cannot point at a path, so
	// only the store link remains and the hint goes with the file.
	view = connectPlatformView(LocaleRussian, "android", subscription, "Android", apps, platforms, connectOptions{})
	if labels := buttonLabels(view); strings.Contains(labels, "⬇️ Happ 4.11.2") || !strings.Contains(labels, "Google Play") {
		t.Fatalf("without a public address: %s", labels)
	}
	if strings.Contains(view.Text, "без VPN") {
		t.Fatal("the hint promised files that are not offered")
	}
}

func TestConnectViewWithoutASubscriptionExplainsItself(t *testing.T) {
	t.Parallel()
	view := connectPlatformView(
		LocaleRussian, "android", remnawave.Subscription{}, "Android",
		[]commerce.ClientApp{{Name: "Happ", Scheme: "happ://add/"}},
		[]commerce.ConnectPlatform{{Slug: "android", Label: "Android"}}, connectOptions{},
	)
	if !strings.Contains(view.Text, "появится после активации") {
		t.Fatalf("a customer without access must be told why: %s", view.Text)
	}
	for _, buttonRow := range view.Keyboard.InlineKeyboard {
		for _, button := range buttonRow {
			if button.CopyText != nil {
				t.Fatal("no link may be offered before access exists")
			}
		}
	}
}

func TestPaymentMethodViewOnlyOffersConfiguredAdapters(t *testing.T) {
	t.Parallel()
	view := paymentMethodView(LocaleEnglish, Plan{PlanVersionID: "a"}, nil, "")
	if !strings.Contains(view.Text, "No payment method is available") {
		t.Fatalf("an installation without providers must say so: %s", view.Text)
	}
	view = paymentMethodView(LocaleEnglish, Plan{PlanVersionID: "a"}, []PaymentChoice{{Provider: "telegram_stars", Currency: "XTR", AmountMinor: 250}}, "")
	if !strings.Contains(buttonLabels(view), "Telegram Stars") || !strings.Contains(buttonLabels(view), "⭐ 250") {
		t.Fatalf("the offered method must show its price: %s", buttonLabels(view))
	}
}

func TestWalletViewRendersBalanceAndHistory(t *testing.T) {
	t.Parallel()
	view := walletView(LocaleEnglish, time.UTC, 25000, 0, "RUB", []WalletEntry{{Type: "referral_reward", AmountMinor: 10000, Currency: "RUB", OccurredAt: time.Now()}}, true)
	if !strings.Contains(view.Text, "250 ₽") || !strings.Contains(view.Text, "referral reward") || !strings.Contains(view.Text, "+100 ₽") {
		t.Fatalf("wallet view is incomplete: %s", view.Text)
	}
	empty := walletView(LocaleRussian, time.UTC, 0, 0, "RUB", nil, false)
	if !strings.Contains(empty.Text, "Операций пока нет") {
		t.Fatalf("empty wallet state is missing: %s", empty.Text)
	}
}

func TestSupportViewsCoverEmptyUnreadAndClosedStates(t *testing.T) {
	t.Parallel()
	if !strings.Contains(supportListView(LocaleEnglish, time.UTC, nil, "").Text, "No requests yet") {
		t.Fatal("the empty support state is missing")
	}
	tickets := []Ticket{{ID: "aaaaaaaa-0000-0000-0000-000000000000", Subject: "Cannot connect", Status: "open", UnreadCount: 2, LastMessageAt: time.Now()}}
	if !strings.Contains(supportListView(LocaleEnglish, time.UTC, tickets, "").Text, "2 new") {
		t.Fatal("unread replies must be visible in the ticket list")
	}
	closed := supportTicketView(LocaleEnglish, time.UTC, Ticket{ID: "a", Status: "closed"}, nil)
	if !strings.Contains(buttonLabels(closed), "Reopen") {
		t.Fatalf("a closed ticket must offer reopening: %s", buttonLabels(closed))
	}
	open := supportTicketView(LocaleEnglish, time.UTC, Ticket{ID: "a", Status: "open"}, []TicketMessage{{Sender: "operator", Body: "<b>hi</b>", CreatedAt: time.Now(), Attachments: []Attachment{{Kind: "document", FileName: "log.txt", SizeBytes: 2048}}}})
	if strings.Contains(open.Text, "<b>hi</b>") {
		t.Fatalf("operator content must be escaped: %s", open.Text)
	}
	if !strings.Contains(open.Text, "log.txt") || !strings.Contains(open.Text, "2.0 KiB") {
		t.Fatalf("attachments must be described: %s", open.Text)
	}
}

func TestNewsViewsMarkUnreadAndHandleAnEmptyInbox(t *testing.T) {
	t.Parallel()
	if !strings.Contains(newsListView(LocaleEnglish, time.UTC, nil).Text, "Nothing new") {
		t.Fatal("the empty news state is missing")
	}
	view := newsListView(LocaleEnglish, time.UTC, []NewsItem{{ID: "a", Title: "Maintenance", Category: "maintenance", PublishedAt: time.Now()}})
	if !strings.Contains(view.Text, "🔵") || !strings.Contains(view.Text, "Maintenance") {
		t.Fatalf("unread posts must be marked: %s", view.Text)
	}
}

func TestAttachmentValidationEnforcesSizeAndType(t *testing.T) {
	t.Parallel()
	if err := (Attachment{Kind: "photo", SizeBytes: 1024}).Validate(); err != nil {
		t.Fatalf("a small photo must be accepted: %v", err)
	}
	if err := (Attachment{Kind: "photo", SizeBytes: maxAttachmentBytes + 1}).Validate(); !errors.Is(err, ErrAttachmentTooBig) {
		t.Fatalf("oversized attachment error = %v, want ErrAttachmentTooBig", err)
	}
	if err := (Attachment{Kind: "video", SizeBytes: 10}).Validate(); !errors.Is(err, ErrAttachmentKind) {
		t.Fatalf("unsupported kind error = %v, want ErrAttachmentKind", err)
	}
	if _, err := collectAttachments(&models.Message{Video: &models.Video{FileID: "x"}}); !errors.Is(err, ErrAttachmentKind) {
		t.Fatalf("video attachment error = %v, want ErrAttachmentKind", err)
	}
	attachments, err := collectAttachments(&models.Message{Document: &models.Document{FileID: "file", FileName: "log.txt", FileSize: 100}})
	if err != nil || len(attachments) != 1 || attachments[0].TelegramFileID != "file" {
		t.Fatalf("document attachment = (%+v, %v)", attachments, err)
	}
	// A voice message and an audio file are kept for the operator; a round
	// video note is refused like any video.
	voice, err := collectAttachments(&models.Message{Voice: &models.Voice{FileID: "voice", FileSize: 4096}})
	if err != nil || len(voice) != 1 || voice[0].Kind != "voice" || voice[0].MimeType != "audio/ogg" {
		t.Fatalf("voice attachment = (%+v, %v)", voice, err)
	}
	audio, err := collectAttachments(&models.Message{Audio: &models.Audio{
		FileID: "audio", FileName: "call.mp3", MimeType: "audio/mpeg", FileSize: 2048}})
	if err != nil || len(audio) != 1 || audio[0].Kind != "audio" || audio[0].FileName != "call.mp3" {
		t.Fatalf("audio attachment = (%+v, %v)", audio, err)
	}
	if _, err := collectAttachments(&models.Message{Voice: &models.Voice{FileID: "big", FileSize: maxAttachmentBytes + 1}}); !errors.Is(err, ErrAttachmentTooBig) {
		t.Fatalf("oversized voice error = %v, want ErrAttachmentTooBig", err)
	}
	if _, err := collectAttachments(&models.Message{VideoNote: &models.VideoNote{FileID: "round"}}); !errors.Is(err, ErrAttachmentKind) {
		t.Fatalf("video note error = %v, want ErrAttachmentKind", err)
	}
}

func TestClassifyDeliveryStopsRetryingBlockedAccounts(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	blocked := ClassifyDelivery(now, errors.New("Forbidden: bot was blocked by the user"))
	if blocked.Code != "bot_blocked" || retryableDelivery(blocked.Code) {
		t.Fatalf("blocked classification = %+v, want a permanent stop", blocked)
	}
	deactivated := ClassifyDelivery(now, errors.New("Forbidden: user is deactivated"))
	if deactivated.Code != "user_deactivated" || retryableDelivery(deactivated.Code) {
		t.Fatalf("deactivated classification = %+v, want a permanent stop", deactivated)
	}
	notStarted := ClassifyDelivery(now, errors.New("Forbidden: bot can't initiate conversation with a user"))
	if notStarted.Code != "not_started" || retryableDelivery(notStarted.Code) {
		t.Fatalf("never-started classification = %+v, want a permanent stop recorded apart from a block", notStarted)
	}
	flood := ClassifyDelivery(now, &telegram.TooManyRequestsError{Message: "Too Many Requests", RetryAfter: 12})
	if flood.Code != "flood_wait" || !flood.RetryAfter.Equal(now.Add(12*time.Second)) {
		t.Fatalf("flood classification = %+v, want a 12 second wait", flood)
	}
	if !retryableDelivery(flood.Code) {
		t.Fatal("a flood wait must remain retryable")
	}
}

func TestFormatMoneyRendersMinorUnitsAndStars(t *testing.T) {
	t.Parallel()
	if got := formatMoney(49900, "RUB"); got != "499 ₽" {
		t.Fatalf("formatMoney(49900, RUB) = %q", got)
	}
	if got := formatMoney(49950, "RUB"); got != "499.50 ₽" {
		t.Fatalf("formatMoney(49950, RUB) = %q", got)
	}
	if got := formatMoney(250, "XTR"); got != "⭐ 250" {
		t.Fatalf("formatMoney(250, XTR) = %q", got)
	}
}

func TestFormatDurationUsesRussianPluralForms(t *testing.T) {
	t.Parallel()
	for days, want := range map[int]string{1: "1 день", 2: "2 дня", 5: "5 дней", 11: "11 дней", 21: "21 день"} {
		if got := formatDuration(LocaleRussian, time.Duration(days)*24*time.Hour); got != want {
			t.Fatalf("formatDuration(%d days) = %q, want %q", days, got, want)
		}
	}
	if got := formatDuration(LocaleEnglish, 365*24*time.Hour); got != "1 year" {
		t.Fatalf("formatDuration(365 days) = %q", got)
	}
}

func TestPreferredCurrencyFavoursTheInstallationDefault(t *testing.T) {
	t.Parallel()
	option := commerce.PaymentOption{Provider: "cryptobot", Enabled: true, Currencies: []string{"USD", "RUB"}}
	if got := preferredCurrency(option, []string{"RUB", "USD"}, "USD"); got != "USD" {
		t.Fatalf("preferredCurrency = %q, want USD", got)
	}
	if got := preferredCurrency(option, []string{"RUB"}, "USD"); got != "RUB" {
		t.Fatalf("preferredCurrency fallback = %q, want RUB", got)
	}
	stars := commerce.PaymentOption{Provider: "telegram_stars", Enabled: true, Currencies: []string{"XTR"}}
	if got := preferredCurrency(stars, []string{"RUB"}, "RUB"); got != "" {
		t.Fatalf("an incompatible adapter must be skipped, got %q", got)
	}
	if got := preferredCurrency(commerce.PaymentOption{Provider: "manual"}, []string{"RUB"}, "RUB"); got != "" {
		t.Fatalf("a disabled adapter must be skipped, got %q", got)
	}
}

func TestSettingsViewExposesEveryCommunicationControl(t *testing.T) {
	t.Parallel()
	preferences := CustomerPreferences{
		Preferences: Preferences{Locale: "ru", ExpiryNotifications: true},
		QuietHours:  commerce.QuietHours{Configured: true, StartHour: 22, EndHour: 8},
	}
	view := customerSettingsView(LocaleEnglish, preferences, 3, longLimit{}, time.Now())
	labels := buttonLabels(view)
	for _, fragment := range []string{"Subscription expiry", "Traffic limit", "Renewal reminders", "Service news", "Marketing messages", "22:00–08:00"} {
		if !strings.Contains(labels, fragment) {
			t.Fatalf("settings is missing %q: %s", fragment, labels)
		}
	}
	if !strings.Contains(view.Text, "3 per week") {
		t.Fatalf("the marketing frequency cap must be disclosed: %s", view.Text)
	}
}

func buttonLabels(view View) string {
	labels := make([]string, 0, 8)
	if view.Keyboard == nil {
		return ""
	}
	for _, buttonRow := range view.Keyboard.InlineKeyboard {
		for _, button := range buttonRow {
			labels = append(labels, button.Text)
		}
	}
	return strings.Join(labels, " | ")
}
