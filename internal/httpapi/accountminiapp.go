package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// MiniAppSettings is how the customer panel behaves when Telegram opens it as
// a Mini App. Both come from the bot section of the installation settings.
type MiniAppSettings struct {
	// Fullscreen asks Telegram to open the Mini App full screen rather than
	// as a sheet; clients older than Bot API 8.0 ignore it and expand.
	Fullscreen bool `json:"fullscreen"`
	// Lite reduces the panel's navigation inside the Mini App to the errands
	// a customer opens it for: their subscription, buying, and support.
	Lite bool `json:"lite"`
	// AppLink is the start of a link that opens the panel inside Telegram, for
	// the panel to append a start parameter to when it shares something. Empty
	// while the bot has no main Mini App in BotFather.
	AppLink string `json:"appLink,omitempty"`
}

// SetMiniApp attaches the reader of the Mini App settings. It must be called
// before Mount; without it the route is not mounted and the panel uses its
// defaults.
func (handlers *AccountHandlers) SetMiniApp(read func(context.Context) MiniAppSettings) {
	handlers.miniApp = read
}

// mountMiniApp serves the Mini App settings. The route is public: the panel
// asks for them before a Mini App visitor has finished signing in, and they
// describe the installation, not anybody's account.
func (handlers *AccountHandlers) mountMiniApp(account chi.Router) {
	if handlers.miniApp == nil {
		return
	}
	account.Get("/miniapp", func(writer http.ResponseWriter, request *http.Request) {
		settings := handlers.miniApp(request.Context())
		if handlers.auth != nil {
			settings.AppLink = handlers.auth.MiniAppLink(request.Context())
		}
		writeJSON(writer, http.StatusOK, settings)
	})
}

// attributeLaunch credits the advertising campaign a Mini App link named,
// `startapp=c_<code>`, as the bot credits `/start c_<code>`.
//
// The argument comes from the launch data Telegram signed and never from the
// request body: a campaign can pay a sign-up bonus, so the page must not be
// able to name one. It runs at sign-in because only a customer created within
// the hour counts, and a new customer always signs in. A failure is logged and
// the sign-in stands.
func (handlers *AccountHandlers) attributeLaunch(ctx context.Context, customerID, startParam string) {
	code, named := strings.CutPrefix(startParam, "c_")
	if !named || customerID == "" || handlers.checkout == nil {
		return
	}
	if err := handlers.checkout.AttributeCampaign(ctx, customerID, code); err != nil {
		handlers.logger.Warn("campaign attribution failed", "error", err)
	}
}
