package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/omniflow/omniflow/internal/accountcheckout"
	"github.com/omniflow/omniflow/internal/accountpg"
	"github.com/omniflow/omniflow/internal/accountreferral"
	"github.com/omniflow/omniflow/internal/accountshop"
	"github.com/omniflow/omniflow/internal/accountsupport"
	"github.com/omniflow/omniflow/internal/analytics"
	"github.com/omniflow/omniflow/internal/customerauthpg"
	"github.com/omniflow/omniflow/internal/platform"
	"github.com/omniflow/omniflow/internal/smartsubpg"
	"github.com/omniflow/omniflow/internal/termsgate"
)

// AccountHandlers serves the customer web panel API.
//
// It is mounted at /v1/account, a third prefix alongside /v1/panel (operator
// session, CSRF, RBAC) and /v1/admin (operator bearer token). The separation is
// the same rule the other two follow: each prefix carries its own middleware,
// and merging any two would mean one silently inherits the other's. A customer
// session must never be able to reach an operator route, and the cheapest way to
// guarantee that is for the two never to share a router.
type AccountHandlers struct {
	auth    *customerauthpg.Service
	avatars AvatarSource
	chat    ChatMessageRemover
	account *accountpg.Service
	// smartSubscription is the smart subscription module; nil leaves its
	// routes unmounted.
	smartSubscription *smartsubpg.Service
	limiter           *platform.RateLimiter
	logger            *slog.Logger
	proxies           *TrustedProxies

	// The four v0.10 surfaces. Each is optional: an installation that sells no
	// digital goods, or runs with no payment provider configured, presents a
	// panel without those screens rather than one whose controls fail when
	// pressed.
	checkout *accountcheckout.Service
	shop     *accountshop.Service
	support  *accountsupport.Service
	referral *accountreferral.Service
	// growth holds the Bedolaga-parity services; see growth.go.
	growth GrowthServices
	// terms holds purchases until the terms are accepted; see accountterms.go.
	terms *termsgate.Gate
	// miniApp reads the Mini App settings; see accountminiapp.go.
	miniApp func(context.Context) MiniAppSettings
	// businessAnalytics records the purchase funnel's steps; see
	// businessanalytics.go.
	businessAnalytics *analytics.Service

	cookieName   string
	cookieSecure bool
	cookiePath   string
}

// AccountOptions configures the customer API.
type AccountOptions struct {
	Auth     *customerauthpg.Service
	Account  *accountpg.Service
	Checkout *accountcheckout.Service
	Shop     *accountshop.Service
	Support  *accountsupport.Service
	Referral *accountreferral.Service
	Limiter  *platform.RateLimiter
	Logger   *slog.Logger
	Proxies  *TrustedProxies
	// Avatars serves customers' Telegram photos; nil without a bot.
	Avatars AvatarSource
	// Chat deletes the bot message a spent sign-in link was delivered in; nil
	// without a bot.
	Chat ChatMessageRemover
	// CookieSecure must be true in production. It is separately configurable
	// only so a plain-HTTP local development stack can sign in at all.
	CookieSecure bool
}

// NewAccountHandlers builds the customer API.
func NewAccountHandlers(options AccountOptions) *AccountHandlers {
	proxies := options.Proxies
	if proxies == nil {
		proxies = &TrustedProxies{}
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// Session-token rotation needs a temporary store to be safe under the
	// burst of parallel requests a page load produces; the limiter already
	// holds the Valkey connection, so it is lent here rather than a second
	// one being threaded through the process wiring. Without a store the
	// identity service skips rotation instead of performing it unsafely.
	if options.Auth != nil && options.Limiter != nil {
		if store := options.Limiter.TemporaryStore(); store != nil {
			options.Auth.SetRotationGrace(store)
		}
	}
	// A Telegram Stars payment is completed through the bot, and its link is
	// built from the bot's @name — resolved by the same lookup the sign-in
	// screen uses, so the two never name different bots.
	if options.Auth != nil && options.Checkout != nil {
		options.Checkout.SetBotUsername(options.Auth.BotUsername)
	}
	return &AccountHandlers{
		auth: options.Auth, avatars: options.Avatars, chat: options.Chat,
		account: options.Account, limiter: options.Limiter,
		logger: logger, proxies: proxies,
		checkout: options.Checkout, shop: options.Shop,
		support: options.Support, referral: options.Referral,
		// The __Host- prefix binds the cookie to this exact origin, so a sibling
		// subdomain cannot set or overwrite a customer's session. It applies
		// only when the cookie is Secure, because a browser rejects a __Host-
		// cookie that is not — see cookiename.go. The name differs from the
		// operator cookie so the two panels can be open in one browser without
		// either replacing the other.
		cookieName:   cookieName(accountSessionCookieBase, options.CookieSecure),
		cookieSecure: options.CookieSecure,
		cookiePath:   "/",
	}
}

// Mount registers the customer routes.
func (handlers *AccountHandlers) Mount(router chi.Router) {
	router.Route("/v1/account", func(account chi.Router) {
		account.Use(CustomerSecurityHeaders)

		// Reachable before sign-in, by definition.
		account.Get("/auth/methods", handlers.signInMethods)
		// Every route that opens a session from a request body is guarded
		// against login CSRF: a cross-site page must not be able to sign a
		// visitor into an account the attacker controls.
		account.With(requireSameOriginJSON).Post("/auth/telegram", handlers.signInWithTelegram)
		account.With(requireSameOriginJSON).Post("/auth/telegram/miniapp", handlers.signInWithMiniApp)
		account.With(requireSameOriginJSON).Post("/auth/telegram/miniapp/avatar", handlers.miniAppAvatar)
		account.With(requireSameOriginJSON).Post("/auth/link", handlers.completeMagicLink)
		account.Get("/auth/email/challenge", handlers.emailSignInChallenge)
		account.With(requireSameOriginJSON).Post("/auth/email", handlers.requestEmailSignIn)
		account.Get("/auth/link", handlers.checkMagicLink)
		// The link is the credential here; see accountexportlink.go.
		if handlers.referral != nil {
			account.Get("/privacy/export/file", handlers.exportByLink)
		}
		account.Get("/auth/oidc/{slug}/start", handlers.startOIDC)
		account.Get("/auth/oidc/{slug}/callback", handlers.callbackOIDC)
		handlers.mountAppAuth(account)
		handlers.mountGrowthPublic(account)
		handlers.mountMiniApp(account)

		account.Group(func(secure chi.Router) {
			secure.Use(handlers.requireCustomerSession)
			secure.Use(handlers.requireCustomerCSRF)

			secure.Get("/me", handlers.currentAccount)
			secure.Get("/avatar", handlers.accountAvatar)
			secure.Patch("/me", handlers.updateProfile)
			secure.Post("/auth/logout", handlers.logout)
			secure.Post("/auth/logout-all", handlers.logoutEverywhere)

			secure.Get("/sessions", handlers.listSessions)
			secure.Delete("/sessions/{sessionID}", handlers.revokeSession)
			secure.Get("/security-events", handlers.listSecurityEvents)

			secure.Get("/sign-in-methods", handlers.listSignInMethods)
			// Unlinking is one of the actions that needs a recent sign-in: a
			// session left open on a shared machine must not be enough to strip
			// somebody's way back into their own account.
			secure.With(handlers.requireRecentAuthentication).
				Delete("/sign-in-methods/{identityID}", handlers.unlinkSignInMethod)
			secure.Get("/sign-in-methods/oidc/{slug}/start", handlers.startOIDCLink)
			// Adding a way in needs a recent sign-in for the same reason removing
			// one does: an open session alone must not be enough to give someone
			// else lasting access to the account.
			secure.With(handlers.requireRecentAuthentication).
				Post("/sign-in-methods/telegram", handlers.linkTelegram)

			secure.Get("/overview", handlers.overview)
			secure.Get("/subscriptions/{subscriptionID}", handlers.subscription)
			secure.Patch("/subscriptions/{subscriptionID}", handlers.renameSubscription)
			secure.Get("/subscriptions/{subscriptionID}/connection", handlers.connection)
			secure.With(handlers.requireRecentAuthentication).
				Post("/subscriptions/{subscriptionID}/rotate-link", handlers.rotateSubscriptionLink)
			secure.With(handlers.requireRecentAuthentication).
				Post("/subscriptions/rotate-links", handlers.rotateAllSubscriptionLinks)

			secure.Get("/subscriptions/{subscriptionID}/devices", handlers.listDevices)
			secure.Delete("/subscriptions/{subscriptionID}/devices/{handle}", handlers.removeDevice)
			secure.Patch("/subscriptions/{subscriptionID}/devices/{handle}", handlers.renameDevice)
			secure.Get("/reminders", handlers.accountReminders)
			secure.Post("/reminders/{reminderID}/dismiss", handlers.dismissReminder)
			secure.With(handlers.requireRecentAuthentication).
				Delete("/subscriptions/{subscriptionID}/devices", handlers.removeAllDevices)

			// The v0.10 surfaces. Each mounts itself only when its service is
			// attached, so the route table describes what this installation can
			// actually do rather than what the binary was compiled with.
			handlers.mountCheckout(secure)
			handlers.mountRenewal(secure)
			handlers.mountChurnFeedback(secure)
			handlers.mountShop(secure)
			handlers.mountSupport(secure)
			handlers.mountReferral(secure)
			handlers.mountGrowth(secure)
			handlers.mountSubscriptionAddons(secure)
			handlers.mountCapacityChanges(secure)
			handlers.mountOffers(secure)
			handlers.mountTerms(secure)
			handlers.mountLive(secure)
			handlers.mountSmartSubscription(secure)
		})
	})
}

// ready reports whether an identity service is attached, answering 503 when it
// is not.
//
// Only the routes reachable before sign-in need this: requireCustomerSession
// refuses everything behind it before any handler runs.
func (handlers *AccountHandlers) ready(writer http.ResponseWriter, request *http.Request) bool {
	if handlers.auth == nil {
		writeProblem(
			writer, request, http.StatusServiceUnavailable,
			"account_unavailable", "The customer panel is not configured",
		)
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Cookies
// ---------------------------------------------------------------------------

func (handlers *AccountHandlers) setSessionCookie(
	writer http.ResponseWriter, token string, expires time.Time,
) {
	http.SetCookie(writer, &http.Cookie{
		Name:     handlers.cookieName,
		Value:    token,
		Path:     handlers.cookiePath,
		Expires:  expires.UTC(),
		HttpOnly: true,
		Secure:   handlers.cookieSecure,
		// Lax rather than Strict so a magic link or an OIDC callback — both of
		// which arrive as cross-site navigations — lands signed in. The CSRF
		// token, not the cookie policy, is what defends the unsafe methods.
		SameSite: http.SameSiteLaxMode,
	})
}

func (handlers *AccountHandlers) clearSessionCookie(writer http.ResponseWriter) {
	http.SetCookie(writer, &http.Cookie{
		Name:     handlers.cookieName,
		Value:    "",
		Path:     handlers.cookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   handlers.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}
