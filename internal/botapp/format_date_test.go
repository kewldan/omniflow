package botapp

import (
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
		if got := formatDate(locale, moment); got != want {
			t.Errorf("formatDate(%s) = %q, want %q", locale, got, want)
		}
	}
	if got := formatDate(LocaleRussian, time.Time{}); got != "—" {
		t.Errorf("zero time = %q, want —", got)
	}
}
