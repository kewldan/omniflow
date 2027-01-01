package botapp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/remnawave"
)

func TestHomeViewShowsTheTrafficAllowance(t *testing.T) {
	t.Parallel()
	view := homeView(LocaleEnglish, time.UTC, remnawave.User{
		Username:          `<admin&friend>`,
		Status:            "ACTIVE",
		TrafficLimitBytes: 10 * 1024 * 1024 * 1024,
		ExpireAt:          time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC),
		Traffic:           remnawave.UserTraffic{UsedBytes: 5 * 1024 * 1024 * 1024},
	})
	if strings.Contains(view.Text, `admin`) {
		t.Fatalf("the panel's technical username reached the customer: %s", view.Text)
	}
	if !strings.Contains(view.Text, "■■■■■□□□□□ 50%") {
		t.Fatalf("traffic progress is missing: %s", view.Text)
	}
}

func TestHomeViewCountsDownAnActiveSubscription(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	cases := []struct {
		status string
		left   time.Duration
		want   string
		bar    bool
	}{
		{"ACTIVE", 62*day + time.Hour, "■■■■■■■■■■\nЕщё 62 дня, до <b>", true},
		{"ACTIVE", 8*day + time.Hour, "■■■□□□□□□□\nЕщё 8 дней, до <b>", true},
		{"ACTIVE", 5*time.Hour + time.Minute, "■□□□□□□□□□\nЕщё 5 часов, до <b>", true},
		{"EXPIRED", -day, "🔴 <b>Истекла</b>\n📅 До: <b>", false},
	}
	for _, test := range cases {
		view := homeView(LocaleRussian, time.UTC, remnawave.User{Status: test.status, ExpireAt: time.Now().Add(test.left)})
		if !strings.Contains(view.Text, test.want) || strings.Contains(view.Text, "■") != test.bar {
			t.Errorf("%s with %s left: %s", test.status, test.left, view.Text)
		}
	}
}

func TestSubscriptionViewProvidesOpenAndCopyActions(t *testing.T) {
	t.Parallel()
	view := subscriptionView(LocaleRussian, time.UTC, remnawave.Subscription{
		Found:           true,
		SubscriptionURL: "https://sub.example/secret",
		User: remnawave.SubscriptionUser{
			DaysLeft:     30,
			TrafficUsed:  "1 GB",
			TrafficLimit: "100 GB",
			ExpiresAt:    time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
			Status:       "ACTIVE",
		},
	})
	rows := view.Keyboard.InlineKeyboard
	if len(rows) < 3 || rows[0][0].URL == "" || rows[1][0].CopyText == nil {
		t.Fatalf("expected open and copy actions: %#v", rows)
	}
}

func TestDevicesViewDoesNotExposeIdentifiers(t *testing.T) {
	t.Parallel()
	platform, model := "iOS", "Phone <Pro>"
	view := devicesView(LocaleEnglish, time.UTC, remnawave.Devices{
		Total: 1,
		Devices: []remnawave.Device{{
			HWID:        "private-hwid-that-must-not-leave-the-server",
			Platform:    &platform,
			DeviceModel: &model,
			UpdatedAt:   time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC),
		}},
	}, nil)
	if !strings.Contains(view.Text, "Phone &lt;Pro&gt;") || !strings.Contains(view.Text, "never displays HWIDs or IP addresses") {
		t.Fatalf("unexpected privacy-safe device view: %s", view.Text)
	}
	for _, row := range view.Keyboard.InlineKeyboard {
		for _, button := range row {
			if strings.Contains(button.CallbackData, "private-hwid") {
				t.Fatalf("HWID leaked into callback data: %q", button.CallbackData)
			}
		}
	}
}

func TestReferralViewBuildsDeepLink(t *testing.T) {
	t.Parallel()
	view := referralView(LocaleEnglish, "omniflow_bot", "ABCDEFGHIJ", 3)
	if !strings.Contains(view.Text, "ABCDEFGHIJ") || !strings.Contains(view.Text, "3") {
		t.Fatalf("referral details are missing: %s", view.Text)
	}
	if len(view.Keyboard.InlineKeyboard) < 3 || view.Keyboard.InlineKeyboard[1][0].CopyText == nil {
		t.Fatalf("referral sharing actions are missing: %#v", view.Keyboard)
	}
	if got := view.Keyboard.InlineKeyboard[1][0].CopyText.Text; got != "https://t.me/omniflow_bot?start=ref_ABCDEFGHIJ" {
		t.Fatalf("unexpected referral link: %s", got)
	}
}

// A programme that pays in subscription days has no money to report: the
// screen words the offer and the earnings in days.
func TestReferralSummaryViewCountsInDays(t *testing.T) {
	t.Parallel()
	view := referralSummaryView(LocaleRussian, "omniflow_bot", ReferralSummary{
		Code: "ABCDEFGHIJ", Invited: 3, Qualified: 2, RewardedDays: 28, Currency: "RUB", Enabled: true,
		InviterRewardDays: 14, InviteeRewardDays: 7,
	})
	for _, want := range []string{
		"ABCDEFGHIJ",
		"Награда пригласившему: <b>14 дней</b>",
		"Награда приглашённому: <b>7 дней</b>",
		"Приглашено: <b>3</b>",
		"Начислено: <b>28 дней</b>",
	} {
		if !strings.Contains(view.Text, want) {
			t.Errorf("the screen is missing %q:\n%s", want, view.Text)
		}
	}
	if strings.Contains(view.Text, "₽") {
		t.Errorf("a programme that pays in days printed money:\n%s", view.Text)
	}
	if got := view.Keyboard.InlineKeyboard[1][0].CopyText.Text; got != "https://t.me/omniflow_bot?start=ref_ABCDEFGHIJ" {
		t.Fatalf("unexpected referral link: %s", got)
	}
}

func TestReferralSummaryViewWordsTheStates(t *testing.T) {
	t.Parallel()
	slots := 1
	paid := referralSummaryView(LocaleEnglish, "omniflow_bot", ReferralSummary{
		Code: "ABCDEFGHIJ", Invited: 2, Qualified: 2, RewardedMinor: 40000, RewardedDays: 14, Currency: "RUB",
		Enabled: true, InviterRewardMinor: 20000, RemainingSlots: &slots, TermsURL: "https://example.test/terms",
	})
	// Both kinds of reward on one history are both named; a side that is
	// promised nothing is a dash, not "0".
	for _, want := range []string{"Inviter reward: <b>200", "Invitee reward: <b>—</b>", " + 14 days", "remaining: <b>1</b>"} {
		if !strings.Contains(paid.Text, want) {
			t.Errorf("the screen is missing %q:\n%s", want, paid.Text)
		}
	}
	terms := false
	for _, buttons := range paid.Keyboard.InlineKeyboard {
		if buttons[0].URL == "https://example.test/terms" {
			terms = true
		}
	}
	if !terms {
		t.Errorf("the published terms are not linked: %#v", paid.Keyboard.InlineKeyboard)
	}

	// Earned nothing yet: a zero in the unit the programme pays in.
	fresh := referralSummaryView(LocaleEnglish, "omniflow_bot", ReferralSummary{
		Code: "ABCDEFGHIJ", Currency: "RUB", Enabled: true, InviterRewardDays: 14, InviteeRewardDays: 7,
	})
	if !strings.Contains(fresh.Text, "Earned: <b>0 days</b>") {
		t.Errorf("a programme in days reports nothing earned as money:\n%s", fresh.Text)
	}

	// Switched off: the code still works for whoever has it, the promise is gone.
	off := referralSummaryView(LocaleEnglish, "omniflow_bot", ReferralSummary{
		Code: "ABCDEFGHIJ", Currency: "RUB", InviterRewardDays: 14,
	})
	if strings.Contains(off.Text, "Inviter reward") || !strings.Contains(off.Text, "disabled") {
		t.Errorf("a disabled programme still promises a reward:\n%s", off.Text)
	}
}

func TestDayCountSpeaksEveryLanguage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		locale Locale
		days   int
		want   string
	}{
		{LocaleRussian, 1, "1 день"}, {LocaleRussian, 3, "3 дня"}, {LocaleRussian, 14, "14 дней"},
		{LocaleEnglish, 1, "1 day"}, {LocaleEnglish, 14, "14 days"},
		{LocaleUkrainian, 1, "1 день"}, {LocaleUkrainian, 3, "3 дні"},
		{LocaleUkrainian, 14, "14 днів"}, {LocaleUkrainian, 21, "21 день"}, {LocaleUkrainian, 0, "0 днів"},
		{LocaleChinese, 14, "14 天"},
		{LocalePersian, 7, "7 روز"},
	}
	for _, test := range cases {
		if got := dayCount(test.locale, test.days); got != test.want {
			t.Errorf("dayCount(%s, %d) = %q, want %q", test.locale, test.days, got, test.want)
		}
	}
}

func TestLoadViewAutoLinksExactTelegramMatch(t *testing.T) {
	t.Parallel()
	store := &fakeIdentityStore{lookupErr: ErrNotLinked}
	service := &fakeRemnawave{telegramUser: remnawave.User{ID: 44, Username: "linked", Status: "ACTIVE"}}
	app := New(slog.New(slog.NewTextHandler(io.Discard, nil)), store, service, "")

	view := app.loadView(context.Background(), 123456789, LocaleEnglish, routeHome)
	if store.linkedTelegram != 123456789 || store.linkedRemnawave != 44 {
		t.Fatalf("identity was not persisted: %#v", store)
	}
	if !strings.Contains(view.Text, "🟢 <b>Active</b>") {
		t.Fatalf("linked account view was not rendered: %s", view.Text)
	}
}

type fakeIdentityStore struct {
	lookupID        int64
	lookupErr       error
	linkedTelegram  int64
	linkedRemnawave int64
}

func (store *fakeIdentityStore) RemnawaveUserID(context.Context, int64) (int64, error) {
	return store.lookupID, store.lookupErr
}

func (store *fakeIdentityStore) Link(_ context.Context, telegramID, remnawaveID int64) (int64, error) {
	store.linkedTelegram = telegramID
	store.linkedRemnawave = remnawaveID
	return remnawaveID, nil
}

func (store *fakeIdentityStore) Preferences(context.Context, int64) (Preferences, error) {
	return Preferences{Locale: "auto", ExpiryNotifications: true, TrafficNotifications: true}, nil
}

func (store *fakeIdentityStore) SetLocale(context.Context, int64, string) error          { return nil }
func (store *fakeIdentityStore) ToggleNotification(context.Context, int64, string) error { return nil }
func (store *fakeIdentityStore) BeginSupport(context.Context, int64) error               { return nil }
func (store *fakeIdentityStore) CancelSession(context.Context, int64) error              { return nil }
func (store *fakeIdentityStore) Session(context.Context, int64) (string, error)          { return "", nil }
func (store *fakeIdentityStore) SubmitSupport(context.Context, int64, int, string) error { return nil }
func (store *fakeIdentityStore) Referral(context.Context, int64) (string, int64, error) {
	return "ABCDEFGHIJ", 0, nil
}
func (store *fakeIdentityStore) AttributeReferral(context.Context, int64, string) error { return nil }

// The connection catalogue. The fake documents one platform with one client, so
// a view test exercises the shape a real installation has rather than the empty
// case, which has its own test.
func (store *fakeIdentityStore) ConnectPlatforms(
	context.Context, string,
) ([]commerce.ConnectPlatform, error) {
	return []commerce.ConnectPlatform{{Slug: "ios", Label: "iOS"}}, nil
}

func (store *fakeIdentityStore) ConnectClients(
	context.Context, string, string,
) ([]commerce.ClientApp, error) {
	return []commerce.ClientApp{{Name: "Happ", Scheme: "happ://add/"}}, nil
}

type fakeRemnawave struct {
	telegramUser remnawave.User
}

func (service *fakeRemnawave) User(context.Context, int64) (remnawave.User, error) {
	return service.telegramUser, nil
}

func (service *fakeRemnawave) UserByTelegramID(context.Context, int64) (remnawave.User, error) {
	if service.telegramUser.ID == 0 {
		return remnawave.User{}, errors.New("missing test user")
	}
	return service.telegramUser, nil
}

func (service *fakeRemnawave) Subscription(context.Context, int64) (remnawave.Subscription, error) {
	return remnawave.Subscription{}, nil
}

func (service *fakeRemnawave) Devices(context.Context, int64) (remnawave.Devices, error) {
	return remnawave.Devices{}, nil
}

func (service *fakeRemnawave) DeleteDevice(context.Context, int64, string) error { return nil }
func (service *fakeRemnawave) DeleteAllDevices(context.Context, int64) error     { return nil }
func (service *fakeRemnawave) RevokeSubscription(context.Context, int64) error   { return nil }

// Protected content makes Telegram block screenshots of the whole chat, and a
// customer asking support for help sends exactly those. The bot never sets it,
// on a screen, an invoice, or a picture.
func TestBotMessagesAreNeverProtectedContent(t *testing.T) {
	t.Parallel()
	params := sendParams(1, subscriptionView(LocaleEnglish, time.UTC, remnawave.Subscription{
		SubscriptionURL: "https://sub.example.test/abc",
	}))
	if params.ProtectContent {
		t.Fatal("a bot message must not be protected content: it blocks screenshots")
	}
}
