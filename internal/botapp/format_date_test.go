package botapp

import (
	"context"
	"testing"
	"time"
)

func TestFormatDateSpeaksTheCustomersLanguage(t *testing.T) {
	t.Parallel()
	moment := time.Date(2099, 7, 3, 17, 43, 0, 0, time.UTC)
	cases := map[Locale]string{
		LocaleEnglish:   "03 Jul 2099, 17:43 UTC",
		LocaleRussian:   "3 июля 2099, 17:43 UTC",
		LocaleUkrainian: "3 липня 2099, 17:43 UTC",
		LocaleChinese:   "2099年7月3日 17:43 UTC",
		LocalePersian:   "3 ژوئیه 2099، 17:43 UTC",
	}
	for locale, want := range cases {
		if got := formatDate(locale, time.UTC, moment); got != want {
			t.Errorf("formatDate(%s) = %q, want %q", locale, got, want)
		}
	}
	if got := formatDate(LocaleRussian, nil, time.Time{}); got != "—" {
		t.Errorf("zero time = %q, want —", got)
	}
}

func TestFormatDateWritesTheCustomersZone(t *testing.T) {
	t.Parallel()
	moscow, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Skip("no tz database:", err)
	}
	tashkent, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Skip("no tz database:", err)
	}
	// 23:30 UTC is already the next day in Moscow.
	moment := time.Date(2026, 11, 29, 23, 30, 0, 0, time.UTC)
	cases := []struct {
		locale Locale
		zone   *time.Location
		want   string
	}{
		{LocaleRussian, moscow, "30 ноября 2026, 02:30 МСК"},
		{LocaleEnglish, moscow, "30 Nov 2026, 02:30 MSK"},
		{LocaleRussian, tashkent, "30 ноября 2026, 04:30 UTC+05"},
		{LocaleRussian, nil, "29 ноября 2026, 23:30 UTC"},
	}
	for _, tc := range cases {
		if got := formatDate(tc.locale, tc.zone, moment); got != tc.want {
			t.Errorf("formatDate(%s, %v) = %q, want %q", tc.locale, tc.zone, got, tc.want)
		}
	}
}

func TestReadingZonePrefersTheCustomersChoice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if got := readingZone(ctx, nil, "Asia/Tashkent").String(); got != "Asia/Tashkent" {
		t.Errorf("chosen zone = %s, want Asia/Tashkent", got)
	}
	// The stored default and an unknown name both fall back to the
	// installation, which is UTC here.
	for _, stored := range []string{"", "UTC", "Not/AZone"} {
		if got := readingZone(ctx, nil, stored); got != time.UTC {
			t.Errorf("readingZone(%q) = %s, want UTC", stored, got)
		}
	}
}
