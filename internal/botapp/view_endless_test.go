package botapp

import (
	"strings"
	"testing"
	"time"

	"github.com/omniflow/omniflow/internal/remnawave"
)

func TestHomeCountsDownOnlyAnEndThatComes(t *testing.T) {
	cases := []struct {
		name   string
		locale Locale
		expire time.Time
		want   string
		absent string
	}{
		{"endless", LocaleRussian, time.Date(2099, time.July, 6, 17, 43, 0, 0, time.UTC), "Бессрочно", "2099"},
		{"endless in English", LocaleEnglish, time.Date(2099, time.July, 6, 17, 43, 0, 0, time.UTC), "No end date", "■"},
		{"a year", LocaleRussian, time.Now().Add(365*24*time.Hour + time.Hour), "Ещё 365 дней", "Бессрочно"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := homeView(test.locale, time.UTC, remnawave.User{Status: "ACTIVE", ExpireAt: test.expire}).Text
			if !strings.Contains(got, test.want) || strings.Contains(got, test.absent) {
				t.Errorf("home = %q, want %q and no %q", got, test.want, test.absent)
			}
		})
	}
}
