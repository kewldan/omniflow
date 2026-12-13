package customerauthpg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The main Mini App is switched in BotFather while the API runs, so the link
// has to appear and disappear without a restart, and a Telegram outage must
// neither hold a request up nor take a working link away.
func TestMiniAppLinkFollowsBotFather(t *testing.T) {
	var state atomic.Value
	state.Store("off")
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		switch state.Load() {
		case "down":
			http.Error(writer, "bad gateway", http.StatusBadGateway)
		case "on":
			_, _ = writer.Write([]byte(`{"ok":true,"result":{"username":"omniflow_bot","has_main_web_app":true}}`))
		default:
			_, _ = writer.Write([]byte(`{"ok":true,"result":{"username":"omniflow_bot"}}`))
		}
	}))
	defer server.Close()

	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC).Unix())
	service := newUsernameService(t, server.URL, func() time.Time { return time.Unix(clock.Load(), 0) })
	ctx := context.Background()

	// settle asks once the answer is stale and waits for the refresh behind it.
	settle := func() string {
		t.Helper()
		_ = service.MiniAppLink(ctx)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			service.mainApp.mu.Lock()
			done := !service.mainApp.refreshing
			service.mainApp.mu.Unlock()
			if done {
				return service.MiniAppLink(ctx)
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("the refresh never finished")
		return ""
	}
	const link = "https://t.me/omniflow_bot?startapp="

	if got := service.MiniAppLink(ctx); got != "" {
		t.Fatalf("before any answer: %q", got)
	}
	if got := settle(); got != "" {
		t.Fatalf("without a main Mini App: %q", got)
	}
	state.Store("on")
	if got := settle(); got != "" {
		t.Fatalf("the answer was asked again too early: %q", got)
	}
	clock.Add(int64(mainAppRefreshAfter.Seconds()))
	if got := settle(); got != link {
		t.Fatalf("after it was switched on: %q", got)
	}
	state.Store("down")
	clock.Add(int64(mainAppRefreshAfter.Seconds()))
	if got := settle(); got != link {
		t.Fatalf("an outage took the link away: %q", got)
	}
	state.Store("off")
	clock.Add(int64(mainAppRefreshAfter.Seconds()))
	if got := settle(); got != "" {
		t.Fatalf("after it was switched off: %q", got)
	}
}
