package botapp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	telegram "github.com/go-telegram/bot"
	"github.com/omniflow/omniflow/internal/remnawave"
)

func TestHarmlessTelegramErrors(t *testing.T) {
	t.Parallel()
	harmless := []error{
		errors.New("Forbidden: bot was blocked by the user"),
		errors.New("Forbidden: user is deactivated"),
		errors.New("Bad Request: chat not found"),
		errors.New("Bad Request: message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message"),
	}
	for _, err := range harmless {
		if !harmlessTelegramError(err) {
			t.Errorf("expected to ignore %q", err)
		}
	}
	failures := []error{
		nil,
		errors.New("Too Many Requests: retry after 5"),
		errors.New("Internal Server Error"),
	}
	for _, err := range failures {
		if harmlessTelegramError(err) {
			t.Errorf("must not ignore %v", err)
		}
	}
}

func failingTelegramStub(t *testing.T, description string) *telegram.Bot {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"ok":false,"error_code":400,"description":"` + description + `"}`))
	}))
	t.Cleanup(server.Close)
	client, err := telegram.New("test-token", telegram.WithServerURL(server.URL), telegram.WithSkipGetMe())
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}
	return client
}

func TestExpectedTelegramRefusalsDoNotLogErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		update string
		error  string
	}{
		{
			name:   "unchanged screen",
			update: actionPrefix + "no-such-action",
			error:  "Bad Request: message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message",
		},
		{
			name:   "blocked bot",
			update: callbackPrefix + routeHome,
			error:  "Forbidden: bot was blocked by the user",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			client := failingTelegramStub(t, testCase.error)
			counter := &levelCounter{}
			store := &cancellingStore{fakeIdentityStore: fakeIdentityStore{lookupID: 44}}
			app := New(slog.New(counter), store,
				&fakeRemnawave{telegramUser: remnawave.User{ID: 44, Username: "linked", Status: "ACTIVE"}}, "")
			app.HandleCallback(context.Background(), client, callbackUpdate(testCase.update))
			if counter.errors != 0 {
				t.Fatalf("expected Telegram refusal logged %d errors", counter.errors)
			}
		})
	}
}
