package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/omniflow/omniflow/internal/customerauth"
	"github.com/omniflow/omniflow/internal/customerauthpg"
	"github.com/omniflow/omniflow/internal/mailer"
)

// accountFlowCookie carries the anti-forgery state, the PKCE verifier, and the
// nonce across an OIDC round trip.
//
// It lives in a short-lived, HttpOnly, SameSite=Lax cookie rather than in the
// database, so an abandoned sign-in leaves nothing to clean up. Lax is required
// rather than Strict: the callback arrives as a cross-site navigation from the
// provider, and Strict would withhold the cookie exactly when it is needed.
//
// It is named like the session cookie beside it, so the __Host- prefix appears
// only when the cookie is Secure — see cookiename.go.
func (handlers *AccountHandlers) accountFlowCookie() string {
	return cookieName(accountOIDCCookieBase, handlers.cookieSecure)
}

type accountFlowState struct {
	Slug     string `json:"slug"`
	State    string `json:"state"`
	Verifier string `json:"verifier"`
	Nonce    string `json:"nonce"`
	Next     string `json:"next"`
	// LinkTo is the customer this flow will attach the identity to, when it was
	// started from inside a session rather than from the sign-in screen. It is
	// sealed into the cookie rather than read from the session on callback so a
	// link flow can never be completed against a different account than the one
	// that started it.
	LinkTo string `json:"linkTo,omitempty"`
	// AppChallenge marks a flow the native app started: the callback returns to
	// the app with a ticket instead of opening a session in the browser. See
	// accountappauth.go.
	AppChallenge string `json:"appChallenge,omitempty"`
}

// signInMethods reports which routes this installation actually offers.
//
// The sign-in screen renders from this rather than from build-time knowledge, so
// an installation with no bot token does not show a Telegram button that cannot
// work, and one with three OIDC providers shows three.
func (handlers *AccountHandlers) signInMethods(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	providers, err := handlers.auth.ListEnabledOIDCButtons(request.Context())
	if err != nil {
		logRequestError(handlers.logger, request, "customer sign-in providers unavailable", "error", err)
		writeProblem(
			writer, request, http.StatusInternalServerError,
			"account_unavailable", "Sign-in methods are unavailable",
		)
		return
	}
	// The widget is loaded by username, so a token without a resolvable username
	// cannot render one. Reporting `telegram: false` there is honest: the route
	// genuinely is not available, and showing a button that never appears would
	// leave the customer staring at a blank space.
	botUsername := handlers.auth.BotUsername(request.Context())
	writeJSON(writer, http.StatusOK, map[string]any{
		"telegram":    botUsername != "",
		"telegramBot": botUsername,
		"magicLink":   handlers.auth.MagicLinkEnabled(),
		"email":       handlers.auth.EmailSignInEnabled(),
		"oidc":        providers,
		// Tells an app this server can complete its provider sign-in, so one
		// talking to an older server offers no button that would strand it.
		"appSignIn": true,
	})
}

// signInWithTelegram accepts a Login Widget payload.
//
// The widget posts `id` and `auth_date` as JSON numbers, so the body is decoded
// by customerauth.WidgetValuesFromJSON rather than into a map of strings: the
// earlier shape answered 400 to every real browser before the signature was
// ever examined.
func (handlers *AccountHandlers) signInWithTelegram(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, maxJSONBody))
	if err != nil {
		writeProblem(writer, request, http.StatusBadRequest, "invalid_request", "Invalid JSON request")
		return
	}
	values, err := customerauth.WidgetValuesFromJSON(raw)
	if err != nil {
		writeProblem(writer, request, http.StatusBadRequest, "invalid_request", "Invalid JSON request")
		return
	}
	result, err := handlers.auth.SignInWithTelegram(request.Context(), values, handlers.requestContext(request))
	handlers.finishSignIn(writer, request, result, err)
}

// signInWithMiniApp accepts the initData a Telegram Mini App holds.
func (handlers *AccountHandlers) signInWithMiniApp(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	var body struct {
		InitData string `json:"initData"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	result, err := handlers.auth.SignInWithMiniApp(
		request.Context(), body.InitData, handlers.requestContext(request),
	)
	if err == nil {
		handlers.attributeLaunch(request.Context(), result.Customer.ID, result.StartParam)
	}
	handlers.finishSignIn(writer, request, result, err)
}

// finishSignIn maps a sign-in outcome onto a cookie and a response.
//
// Every failure that is not an operational error answers the same way: the
// installation must not become an oracle for which Telegram accounts or which
// external identities are known to it.
func (handlers *AccountHandlers) finishSignIn(
	writer http.ResponseWriter, request *http.Request,
	result customerauthpg.SignInResult, err error,
) {
	switch {
	case errors.Is(err, customerauthpg.ErrTelegramUnset):
		writeProblem(
			writer, request, http.StatusNotFound,
			"method_unavailable", "That sign-in method is not available",
		)
		return
	case errors.Is(err, customerauthpg.ErrAccountInactive):
		writeProblem(
			writer, request, http.StatusForbidden,
			"account_unavailable", "This account is not available",
		)
		return
	case errors.Is(err, customerauthpg.ErrSignupClosed):
		writeProblem(
			writer, request, http.StatusForbidden,
			"signup_closed", "New accounts are by invitation only",
		)
		return
	case errors.Is(err, customerauthpg.ErrSignInRejected):
		writeProblem(writer, request, http.StatusUnauthorized, "sign_in_rejected", "Sign-in could not be completed")
		return
	case errors.Is(err, customerauth.ErrIdentityTaken):
		// Two records claim this Telegram account — an unlinked identity on one
		// customer and a Remnawave mapping on another — and neither may be
		// chosen silently. The refusal says the identity is in use and no more.
		writeProblem(
			writer, request, http.StatusConflict,
			"identity_taken", "This sign-in method is attached to another account",
		)
		return
	case err != nil:
		logRequestError(handlers.logger, request, "customer sign-in failed", "error", err)
		writeProblem(writer, request, http.StatusInternalServerError, "sign_in_unavailable", "Sign-in is unavailable")
		return
	}

	handlers.supersedePriorSession(request, result)
	handlers.setSessionCookie(writer, result.Token, result.ExpiresAt)
	writeJSON(writer, http.StatusOK, map[string]any{
		"customer": map[string]any{
			"id": result.Customer.ID, "locale": result.Customer.Locale,
			"timezone": result.Customer.Timezone, "status": result.Customer.Status,
		},
		"expiresAt": result.ExpiresAt.Format(time.RFC3339),
	})
}

// supersedePriorSession ends the session the browser already held, when the
// sign-in that just completed belongs to the same customer.
//
// That is the re-authentication case: a customer sent back to the sign-in
// screen because their session was too old for a sensitive action. They asked
// for a fresher session, not for a second one. A cookie for a different
// customer — somebody signing into another account on a shared machine — is
// left alone; the new cookie replaces it in the browser and the old session
// ends on its own schedule, because ending it would let one customer sign
// another out by knowing nothing more than the address of this screen.
//
// Best-effort throughout: a failure here must not turn a successful sign-in
// into an error.
func (handlers *AccountHandlers) supersedePriorSession(
	request *http.Request, result customerauthpg.SignInResult,
) {
	cookie, err := request.Cookie(handlers.cookieName)
	if err != nil || cookie.Value == "" {
		return
	}
	prior, err := handlers.auth.Resolve(request.Context(), cookie.Value)
	if err != nil || prior.Customer.ID != result.Customer.ID || prior.SessionID == result.SessionID {
		return
	}
	if err = handlers.auth.SupersedeSession(request.Context(), prior.Customer.ID, prior.SessionID); err != nil {
		handlers.logger.Warn("prior customer session could not be superseded", "error", err)
	}
}

// magicLinkConfirmPath is the page that asks the customer to confirm a link
// sign-in and then POSTs it. The token travels in the fragment, which a browser
// never sends to a server and never puts in a Referer header.
const magicLinkConfirmPath = "/account/sign-in/confirm"

// checkMagicLink is where a link the bot delivered lands.
//
// It is a GET because the customer arrives by tapping a link in a chat, and for
// exactly that reason it does not sign anyone in: any page can make a browser
// perform a GET, so a link requested for the attacker's own account and planted
// in a victim's browser would otherwise sign the victim into it. It checks the
// token without spending it and hands off to the confirmation page, whose POST
// to /v1/account/auth/link opens the session.
func (handlers *AccountHandlers) checkMagicLink(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	token := request.URL.Query().Get("token")
	if token == "" {
		handlers.redirectToSignIn(writer, request, "link_invalid")
		return
	}
	switch err := handlers.auth.CheckMagicLink(request.Context(), token); {
	case errors.Is(err, customerauth.ErrMagicLinkUnavailable):
		handlers.redirectToSignIn(writer, request, "method_unavailable")
		return
	case errors.Is(err, customerauth.ErrMagicLinkInvalid):
		if handlers.holdsLiveSession(writer, request) {
			http.Redirect(writer, request, accountHomePath, http.StatusFound)
			return
		}
		handlers.redirectToSignIn(writer, request, "link_invalid")
		return
	case err != nil:
		logRequestError(handlers.logger, request, "magic-link check failed", "error", err)
		handlers.redirectToSignIn(writer, request, "sign_in_failed")
		return
	}
	// CustomerSecurityHeaders already marks this no-store and no-referrer,
	// which matters here: the Location carries a live credential.
	http.Redirect(writer, request, magicLinkConfirmPath+"#token="+url.QueryEscape(token), http.StatusFound)
}

// accountHomePath is the panel a signed-in customer lands on.
const accountHomePath = "/account"

// holdsLiveSession reports whether the request carries a session cookie that
// still resolves, reissuing the cookie when the lookup rotated its token.
//
// A spent link is opened again by a browser that is already signed in by it.
// Chrome on Android switching a tab to its desktop version reloads the tab's
// original request URL — the link the customer tapped, not the panel the
// confirmation page moved on to — so answering "this link is no longer valid"
// there shows the sign-in screen to somebody whose session is fine, and reads
// as being signed out. Such a browser is sent to the panel instead. This opens
// nothing: the session was already this browser's.
func (handlers *AccountHandlers) holdsLiveSession(
	writer http.ResponseWriter, request *http.Request,
) bool {
	cookie, err := request.Cookie(handlers.cookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	principal, err := handlers.auth.Resolve(request.Context(), cookie.Value)
	if err != nil {
		return false
	}
	if principal.RotatedToken != "" {
		handlers.setSessionCookie(writer, principal.RotatedToken, principal.ExpiresAt)
	}
	return true
}

// emailSignInChallenge issues the puzzle a browser solves before it may ask for
// a sign-in e-mail. It stores nothing, so it needs no limit of its own.
func (handlers *AccountHandlers) emailSignInChallenge(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	challenge, expires, err := handlers.auth.EmailSignInChallenge()
	switch {
	case errors.Is(err, customerauth.ErrMagicLinkUnavailable):
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That sign-in method is not available")
	case err != nil:
		logRequestError(handlers.logger, request, "sign-in challenge failed", "error", err)
		writeProblem(writer, request, http.StatusInternalServerError, "account_unavailable", "Sign-in is unavailable")
	default:
		writeJSON(writer, http.StatusOK, map[string]any{
			"challenge": challenge, "bits": customerauthpg.EmailProofBits, "expiresAt": expires,
		})
	}
}

// spendEmailProof claims a challenge so that its answer sends one e-mail, not
// many. Like the limits, it fails closed when the store is unreachable.
func (handlers *AccountHandlers) spendEmailProof(request *http.Request, challenge string) bool {
	if handlers.limiter == nil {
		return true
	}
	digest := sha256.Sum256([]byte(challenge))
	claimed, err := handlers.limiter.Once(
		request.Context(), "account_email_proof", hex.EncodeToString(digest[:]), customerauthpg.EmailProofLifetime,
	)
	if err != nil {
		handlers.logger.Warn("sign-in proof store unavailable", "error", err)
		return false
	}
	return claimed
}

// requestEmailSignIn e-mails a one-time sign-in link.
//
// The answer is 202 whether or not the address belongs to a customer, so the
// form cannot be used to learn who has an account. It is throttled per address
// inside the service and per client address here.
func (handlers *AccountHandlers) requestEmailSignIn(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	var body struct {
		Email  string                    `json:"email"`
		Locale string                    `json:"locale"`
		Proof  customerauthpg.EmailProof `json:"proof"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	switch err := handlers.auth.CheckEmailProof(body.Proof); {
	case errors.Is(err, customerauth.ErrMagicLinkUnavailable):
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That sign-in method is not available")
		return
	case err != nil:
		writeProblem(writer, request, http.StatusForbidden, "proof_rejected", "The sign-in check has expired or was not completed; try again")
		return
	}
	requestContext := handlers.requestContext(request)
	subject := ""
	if requestContext.IP != nil {
		subject = requestContext.IP.String()
	}
	if !handlers.allowPrivacyRate(request, "account_email_signin", subject, 10, time.Hour) {
		writeProblem(writer, request, http.StatusTooManyRequests, "rate_limited", "Too many sign-in e-mails were requested; try again later")
		return
	}
	if !handlers.spendEmailProof(request, body.Proof.Challenge) {
		writeProblem(writer, request, http.StatusForbidden, "proof_rejected", "The sign-in check has expired or was not completed; try again")
		return
	}
	err := handlers.auth.RequestEmailSignIn(request.Context(), body.Email, body.Locale, requestContext)
	switch {
	case errors.Is(err, customerauth.ErrMagicLinkUnavailable):
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That sign-in method is not available")
	case errors.Is(err, customerauthpg.ErrEmailInvalid):
		if errors.Is(err, mailer.ErrPermanent) {
			// A warning, not an error: a mistyped address needs no operator,
			// but a run of these would mean the provider refuses the sender.
			handlers.logger.WarnContext(request.Context(), "sign-in e-mail refused by the mail provider", "error", err)
		}
		writeProblem(writer, request, http.StatusUnprocessableEntity, "email_invalid", "Enter a valid e-mail address")
	case errors.Is(err, customerauth.ErrMagicLinkThrottled):
		writeProblem(writer, request, http.StatusTooManyRequests, "rate_limited", "Too many sign-in e-mails were requested; try again later")
	case err != nil:
		logRequestError(handlers.logger, request, "sign-in e-mail failed", "error", err)
		writeProblem(writer, request, http.StatusBadGateway, "email_failed", "The sign-in e-mail could not be sent")
	default:
		writer.WriteHeader(http.StatusAccepted)
	}
}

// completeMagicLink redeems a link from the confirmation page.
//
// The token is consumed and the session opened in one transaction. The route
// sits behind requireSameOriginJSON, so a cross-site page can neither submit it
// as a form nor fetch it: it is the customer's own click on this origin that
// signs them in.
func (handlers *AccountHandlers) completeMagicLink(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	result, err := handlers.auth.CompleteMagicLink(request.Context(), body.Token, handlers.requestContext(request))
	switch {
	case errors.Is(err, customerauth.ErrMagicLinkUnavailable):
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That sign-in method is not available")
		return
	case errors.Is(err, customerauth.ErrMagicLinkInvalid):
		writeProblem(writer, request, http.StatusUnauthorized, "link_invalid", "That sign-in link is not valid")
		return
	}
	handlers.finishSignIn(writer, request, result, err)
	if err == nil && result.LinkMessage != nil && handlers.chat != nil {
		handlers.deleteLinkMessage(*result.LinkMessage)
	}
}

// ChatMessageRemover deletes one message from a Telegram chat.
type ChatMessageRemover interface {
	DeleteMessage(ctx context.Context, chatID int64, messageID int) error
}

// deleteLinkMessage removes the bot message a spent link was delivered in.
// The customer is already signed in, so this runs apart from the request and
// a failure is only logged: Telegram refuses to delete a message older than
// two days, and the customer may have deleted it themselves.
func (handlers *AccountHandlers) deleteLinkMessage(message customerauthpg.ChatMessage) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := handlers.chat.DeleteMessage(ctx, message.ChatID, message.MessageID); err != nil {
			handlers.logger.Info("the sign-in link message was not deleted", "error", err)
		}
	}()
}

// ---------------------------------------------------------------------------
// OIDC
// ---------------------------------------------------------------------------

func (handlers *AccountHandlers) startOIDC(writer http.ResponseWriter, request *http.Request) {
	handlers.beginOIDCFlow(writer, request, accountFlowState{
		Next: safeNextPath(request.URL.Query().Get("next"), "/account"),
	})
}

// startOIDCLink begins the same flow from inside a session, to attach a provider
// to the account the customer already holds.
func (handlers *AccountHandlers) startOIDCLink(writer http.ResponseWriter, request *http.Request) {
	principal, ok := CustomerFrom(request.Context())
	if !ok {
		writeProblem(writer, request, http.StatusUnauthorized, "unauthenticated", "Sign-in is required")
		return
	}
	// Adding a way in needs a recent sign-in, as linking Telegram and
	// unlinking anything do. This route is a browser navigation rather than a
	// fetch, so the refusal is a redirect back to the screen, not a problem
	// document the browser would show raw.
	if principal.ReauthenticationRequired {
		http.Redirect(writer, request, "/account/security?error=reauthentication_required", http.StatusFound)
		return
	}
	handlers.beginOIDCFlow(writer, request, accountFlowState{
		Next:   safeNextPath(request.URL.Query().Get("next"), "/account"),
		LinkTo: principal.Customer.ID,
	})
}

// beginOIDCFlow sends the browser to the provider. The caller fills in what the
// callback is for; the flow's own secrets are added here.
func (handlers *AccountHandlers) beginOIDCFlow(
	writer http.ResponseWriter, request *http.Request, state accountFlowState,
) {
	if !handlers.ready(writer, request) {
		return
	}
	slug := chi.URLParam(request, "slug")
	flow, err := handlers.auth.BeginOIDC(request.Context(), slug, handlers.oidcRedirectURL(request, slug))
	if errors.Is(err, customerauthpg.ErrOIDCDisabled) {
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That provider is not available")
		return
	}
	if err != nil {
		logRequestError(handlers.logger, request, "customer OIDC flow could not start", "slug", slug, "error", err)
		writeProblem(writer, request, http.StatusBadGateway, "provider_unavailable", "The provider did not respond")
		return
	}

	state.Slug, state.State, state.Verifier, state.Nonce = slug, flow.State, flow.Verifier, flow.Nonce
	sealed, err := handlers.sealAccountFlow(state)
	if err != nil {
		writeProblem(writer, request, http.StatusInternalServerError, "sign_in_unavailable", "Sign-in could not start")
		return
	}
	http.SetCookie(writer, &http.Cookie{
		Name: handlers.accountFlowCookie(), Value: sealed, Path: "/",
		Expires:  time.Now().Add(customerauthpg.OIDCFlowTTL).UTC(),
		HttpOnly: true, Secure: handlers.cookieSecure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(writer, request, flow.AuthorizationURL, http.StatusFound)
}

func (handlers *AccountHandlers) callbackOIDC(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	slug := chi.URLParam(request, "slug")
	cookie, err := request.Cookie(handlers.accountFlowCookie())
	if err != nil || cookie.Value == "" {
		handlers.redirectToSignIn(writer, request, "sign_in_expired")
		return
	}
	// The flow cookie is single-use; clearing it first means a replayed callback
	// cannot be processed twice even if the exchange below succeeds.
	handlers.clearAccountFlowCookie(writer)

	flow, err := handlers.openAccountFlow(cookie.Value)
	if err != nil || flow.Slug != slug {
		handlers.redirectToSignIn(writer, request, "sign_in_expired")
		return
	}
	query := request.URL.Query()
	if query.Get("error") != "" {
		if flow.AppChallenge != "" {
			redirectToApp(writer, request, "error", "sign_in_denied")
			return
		}
		handlers.redirectToSignIn(writer, request, "sign_in_denied")
		return
	}
	// Comparing the returned state against the one we issued is what stops an
	// attacker feeding their own authorization code into this browser.
	if query.Get("state") == "" || query.Get("state") != flow.State {
		handlers.redirectToSignIn(writer, request, "sign_in_expired")
		return
	}

	if flow.AppChallenge != "" {
		handlers.returnToApp(writer, request, flow)
		return
	}

	redirectURL := handlers.oidcRedirectURL(request, slug)
	// VK ID appends a device_id its token endpoint requires, and wants the
	// state echoed; other providers send neither and ignore it.
	request = request.WithContext(customerauthpg.WithOIDCCallback(request.Context(), customerauthpg.OIDCCallback{
		DeviceID: query.Get("device_id"), State: query.Get("state"),
	}))
	if flow.LinkTo != "" {
		handlers.finishOIDCLink(writer, request, flow, query.Get("code"), redirectURL)
		return
	}

	result, err := handlers.auth.CompleteOIDCSignIn(
		request.Context(), slug, query.Get("code"), flow.Verifier, flow.Nonce, redirectURL,
		handlers.requestContext(request),
	)
	switch {
	case errors.Is(err, customerauth.ErrUnverifiedEmail):
		handlers.redirectToSignIn(writer, request, "unverified_email")
		return
	case errors.Is(err, customerauthpg.ErrAccountInactive):
		handlers.redirectToSignIn(writer, request, "account_unavailable")
		return
	case errors.Is(err, customerauthpg.ErrSignupClosed):
		handlers.redirectToSignIn(writer, request, "signup_closed")
		return
	case err != nil:
		handlers.logger.Warn("customer OIDC sign-in failed", "slug", slug, "error", err)
		handlers.redirectToSignIn(writer, request, "sign_in_failed")
		return
	}

	handlers.supersedePriorSession(request, result)
	handlers.setSessionCookie(writer, result.Token, result.ExpiresAt)
	next := flow.Next
	if next == "" {
		next = "/account"
	}
	http.Redirect(writer, request, next, http.StatusFound)
}

// finishOIDCLink completes a flow that was started from inside a session.
func (handlers *AccountHandlers) finishOIDCLink(
	writer http.ResponseWriter, request *http.Request,
	flow accountFlowState, code, redirectURL string,
) {
	err := handlers.auth.LinkOIDCIdentity(
		request.Context(), flow.LinkTo, flow.Slug, code, flow.Verifier, flow.Nonce, redirectURL,
		handlers.requestContext(request),
	)
	destination := "/account/security"
	switch {
	case errors.Is(err, customerauth.ErrIdentityTaken):
		// The refusal says the identity is in use, never whose account it is on.
		destination += "?error=identity_taken"
	case errors.Is(err, customerauth.ErrUnverifiedEmail):
		destination += "?error=unverified_email"
	case err != nil:
		handlers.logger.Warn("customer OIDC link failed", "slug", flow.Slug, "error", err)
		destination += "?error=link_failed"
	default:
		destination += "?linked=" + url.QueryEscape(flow.Slug)
	}
	http.Redirect(writer, request, destination, http.StatusFound)
}

// ---------------------------------------------------------------------------
// Flow cookie
// ---------------------------------------------------------------------------

// sealAccountFlow encrypts the flow state with the installation's data key, so a
// browser holding the cookie can neither read nor forge its contents.
func (handlers *AccountHandlers) sealAccountFlow(state accountFlowState) (string, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	sealed, err := handlers.auth.SealFlowState(encoded)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (handlers *AccountHandlers) openAccountFlow(value string) (accountFlowState, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return accountFlowState{}, err
	}
	opened, err := handlers.auth.OpenFlowState(raw)
	if err != nil {
		return accountFlowState{}, err
	}
	var state accountFlowState
	if err = json.Unmarshal(opened, &state); err != nil {
		return accountFlowState{}, err
	}
	return state, nil
}

func (handlers *AccountHandlers) clearAccountFlowCookie(writer http.ResponseWriter) {
	http.SetCookie(writer, &http.Cookie{
		Name: handlers.accountFlowCookie(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: handlers.cookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

// oidcRedirectURL rebuilds the callback URL. It must match byte for byte between
// the authorization request and the token exchange, which is why it is derived
// in one place rather than configured twice.
func (handlers *AccountHandlers) oidcRedirectURL(request *http.Request, slug string) string {
	scheme := "https"
	// Only a deployment that has explicitly turned off cookie security is
	// expected to be reachable over plain HTTP.
	if !handlers.cookieSecure && request.TLS == nil {
		scheme = "http"
	}
	return scheme + "://" + request.Host + "/v1/account/auth/oidc/" + slug + "/callback"
}

func (handlers *AccountHandlers) redirectToSignIn(
	writer http.ResponseWriter, request *http.Request, reason string,
) {
	http.Redirect(writer, request, "/account/sign-in?error="+url.QueryEscape(reason), http.StatusFound)
}

// trimmedQuery reads a query parameter with surrounding whitespace removed.
func trimmedQuery(request *http.Request, key string) string {
	return strings.TrimSpace(request.URL.Query().Get(key))
}
