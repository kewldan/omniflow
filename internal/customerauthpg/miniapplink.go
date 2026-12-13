package customerauthpg

import (
	"context"
	"net/url"
	"sync"
	"time"
)

// mainAppRefreshAfter is how long an answer about the main Mini App is used
// before it is asked again. The operator switches it in BotFather, outside
// Omniflow, so the answer has to expire on its own.
const mainAppRefreshAfter = 10 * time.Minute

// telegramMainApp remembers whether the bot has a main Mini App.
type telegramMainApp struct {
	mu         sync.Mutex
	username   string
	enabled    bool
	checkedAt  time.Time
	refreshing bool
}

// MiniAppLink returns the start of a link that opens the customer panel as the
// bot's main Mini App, `https://t.me/<bot>?startapp=`, for the caller to
// append a start parameter to. It is empty while the bot has no main Mini App:
// Telegram answers such a link with an error instead of opening anything.
//
// The bot API is never waited for. The answer is the last one known and a
// stale one is refreshed behind the request, so a Telegram outage costs the
// panel nothing; until the first answer arrives the link is simply absent.
func (service *Service) MiniAppLink(ctx context.Context) string {
	if service.botToken == "" {
		return ""
	}
	cache := &service.mainApp
	cache.mu.Lock()
	defer cache.mu.Unlock()

	stale := cache.checkedAt.IsZero() || service.now().Sub(cache.checkedAt) >= mainAppRefreshAfter
	if stale && !cache.refreshing {
		cache.refreshing = true
		go service.refreshMainApp(context.WithoutCancel(ctx))
	}
	if !cache.enabled || cache.username == "" {
		return ""
	}
	return "https://t.me/" + url.PathEscape(cache.username) + "?startapp="
}

// refreshMainApp asks the bot API once. A failure keeps the previous answer
// and is not retried before the next refresh is due.
func (service *Service) refreshMainApp(ctx context.Context) {
	profile, ok := service.fetchBotProfile(ctx)
	cache := &service.mainApp
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.refreshing = false
	cache.checkedAt = service.now()
	if ok {
		cache.username, cache.enabled = profile.Username, profile.HasMainWebApp
	}
}
