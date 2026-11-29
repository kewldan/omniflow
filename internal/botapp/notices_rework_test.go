package botapp

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestReminderSaysWhenInWords(t *testing.T) {
	t.Parallel()
	cases := map[int]string{0: "сегодня", 1: "завтра", 3: "через 3 дня", 5: "через 5 дней"}
	for days, want := range cases {
		if got := whenPhrase(LocaleRussian, days); got != want {
			t.Errorf("whenPhrase(%d) = %q, want %q", days, got, want)
		}
	}
	var none notices
	view := expiryAlertView(none, LocaleRussian, 0, "")
	if strings.Contains(view.Text, "0 дн") || !strings.Contains(view.Text, "сегодня") {
		t.Fatalf("expiry on the last day = %q", view.Text)
	}
}

// The renewal notice leads with one button that names the price.
func TestRenewalNoticeNamesThePrice(t *testing.T) {
	t.Parallel()
	var none notices
	entitlement := Entitlement{PlanName: "Стандартный", SubscriptionID: "s", AmountMinor: 22900, Currency: "RUB", EndsAt: time.Now().Add(24 * time.Hour)}
	view := renewalReminderView(none, LocaleRussian, time.UTC, entitlement, 1)
	if first := view.Keyboard.InlineKeyboard[0][0].Text; first != "♻️ Продлить за 229 ₽" {
		t.Fatalf("first button = %q", first)
	}
	if !strings.Contains(view.Text, "завтра") || !strings.Contains(view.Text, "«Стандартный»") {
		t.Fatalf("renewal text = %q", view.Text)
	}
	// Without a price the button says only what it does.
	entitlement.AmountMinor = 0
	view = renewalReminderView(none, LocaleRussian, time.UTC, entitlement, 1)
	if first := view.Keyboard.InlineKeyboard[0][0].Text; first != text(LocaleRussian, "menu.renew") {
		t.Fatalf("first button without a price = %q", first)
	}
}

func TestWinbackButtonNamesTheDiscountedPrice(t *testing.T) {
	t.Parallel()
	entitlement := Entitlement{PlanVersionID: "pv", AmountMinor: 22900, Currency: "RUB"}
	view := winbackView(LocaleRussian, entitlement, WinbackWave{Number: 3, Percent: 20}, "CODE42", time.Now().Add(24*time.Hour))
	if first := view.Keyboard.InlineKeyboard[0][0].Text; first != "♻️ Вернуться за 183.20 ₽ вместо 229 ₽" {
		t.Fatalf("first button = %q", first)
	}
	if strings.Contains(view.Text, "CODE42") {
		t.Fatalf("the code is printed: %q", view.Text)
	}
}

func TestTrafficAtTheLimitSaysItHasRunOut(t *testing.T) {
	t.Parallel()
	var none notices
	warning := trafficAlertView(none, LocaleRussian, 80, "")
	exhausted := trafficAlertView(none, LocaleRussian, 100, "")
	if warning.Text == exhausted.Text || !strings.Contains(exhausted.Text, "закончился") {
		t.Fatalf("80%% = %q, 100%% = %q", warning.Text, exhausted.Text)
	}
}

func TestTrialEndingNamesThePlanOnce(t *testing.T) {
	t.Parallel()
	now := time.Now()
	view := trialEndingView(LocaleRussian, Entitlement{PlanName: "Пробный период", EndsAt: now.Add(6 * time.Hour)}, now)
	if strings.Count(view.Text, "Пробный период") != 1 {
		t.Fatalf("trial ending = %q", view.Text)
	}
}

// A loyalty level without a discount has nothing to tell the customer.
func TestLoyaltyLevelWithoutDiscountIsNotSent(t *testing.T) {
	t.Parallel()
	notifier := &Notifier{}
	ctx := context.Background()
	if _, ok := notifier.eventNoticeView(ctx, LocaleRussian, pendingEventNotice{Kind: "loyalty_tier",
		Params: eventNoticeParams{NameRU: "Любимый пользователь"}}); ok {
		t.Fatal("a level without a discount was announced")
	}
	view, ok := notifier.eventNoticeView(ctx, LocaleRussian, pendingEventNotice{Kind: "loyalty_tier",
		Params: eventNoticeParams{NameRU: "VIP", DiscountBPS: 2000}})
	if !ok || !strings.Contains(view.Text, "20%") || view.Keyboard == nil {
		t.Fatalf("a level with a discount = %+v, %v", view, ok)
	}
}

func TestNewsNotificationCarriesThePost(t *testing.T) {
	t.Parallel()
	view := newsAlertView(LocaleRussian, PendingNewsAnnouncement{Category: "announcement", Title: "Скидка 20%", Body: "До воскресенья <всё> дешевле."})
	if !strings.Contains(view.Text, "До воскресенья &lt;всё&gt; дешевле.") {
		t.Fatalf("news notification = %q", view.Text)
	}
	if view.Keyboard == nil {
		t.Fatal("an announcement should lead to the plans")
	}
	incident := newsAlertView(LocaleRussian, PendingNewsAnnouncement{Category: "incident", Title: "Сбой", Body: "Чиним."})
	if incident.Keyboard != nil {
		t.Fatal("an incident needs no button")
	}
}

func TestNoticesFallBackToEnglish(t *testing.T) {
	t.Parallel()
	var none notices
	if got := expiryAlertView(none, LocaleUkrainian, 3, ""); strings.TrimSpace(got.Text) == "" {
		t.Fatal("a Ukrainian expiry notice rendered empty")
	}
}
