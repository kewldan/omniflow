package botapp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"sync"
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

// photoMessageStub is a Telegram that refuses to edit text, as it does for a
// photo, and records the methods called.
func photoMessageStub(t *testing.T) (*telegram.Bot, func() []string) {
	t.Helper()
	var mutex sync.Mutex
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		method := path.Base(request.URL.Path)
		mutex.Lock()
		methods = append(methods, method)
		mutex.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		switch method {
		case "editMessageText":
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: there is no text in the message to edit"}`))
		case "sendMessage":
			_, _ = writer.Write([]byte(`{"ok":true,"result":{"message_id":8,"date":1,"chat":{"id":44,"type":"private"}}}`))
		default:
			_, _ = writer.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	t.Cleanup(server.Close)
	client, err := telegram.New("test-token", telegram.WithServerURL(server.URL), telegram.WithSkipGetMe())
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}
	return client, func() []string {
		mutex.Lock()
		defer mutex.Unlock()
		return slices.Clone(methods)
	}
}

// A broadcast with a picture carries buttons under a photo, which cannot be
// edited into a screen. The screen must arrive as a new message, once, and the
// press is no error.
func TestButtonUnderAPhotoOpensItsScreenAsANewMessage(t *testing.T) {
	t.Parallel()
	for _, data := range []string{callbackPrefix + routePlans, callbackPrefix + routeHome, actionPrefix + "no-such-action"} {
		t.Run(data, func(t *testing.T) {
			t.Parallel()
			client, methods := photoMessageStub(t)
			counter := &levelCounter{}
			store := &cancellingStore{fakeIdentityStore: fakeIdentityStore{lookupID: 44}}
			app := New(slog.New(counter), store,
				&fakeRemnawave{telegramUser: remnawave.User{ID: 44, Username: "linked", Status: "ACTIVE"}}, "")
			app.HandleCallback(context.Background(), client, callbackUpdate(data))
			sent := 0
			for _, method := range methods() {
				if method == "sendMessage" {
					sent++
				}
			}
			if sent != 1 || counter.errors != 0 {
				t.Fatalf("sent %d screens and logged %d errors, want 1 and 0; calls: %v", sent, counter.errors, methods())
			}
		})
	}
}
