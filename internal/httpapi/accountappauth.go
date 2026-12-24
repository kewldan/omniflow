package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/omniflow/omniflow/internal/customerauth"
	"github.com/omniflow/omniflow/internal/customerauthpg"
)

// appSignInURL is where a provider sign-in started by the native app returns:
// an address the browser hands to the app rather than loads.
const appSignInURL = "omniflow://sign-in"

// appTicketTTL bounds the time between the provider's answer and the app
// redeeming it. The app does so the moment it is opened, and a provider's own
// authorization code does not live much longer.
const appTicketTTL = 5 * time.Minute

// appChallengePattern is an unpadded base64url SHA-256 digest, the S256 form of
// RFC 7636.
var appChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// appTicket carries a provider's answer from the browser to the app.
//
// A sign-in has to end in the app's own HTTP client, and the browser that
// completed it shares no cookies with that client. So the callback opens no
// session: it seals the provider's still unspent authorization code and gives
// it to the app, whose redemption performs the exchange and receives the
// session. Nothing is stored. The provider accepts its code once, which makes
// the ticket single-use, and the session records the app's own address and user
// agent rather than the browser's.
//
// Challenge is what makes the ticket safe to pass through a custom URL scheme,
// which any app on the device may register: only the app that started the flow
// holds the verifier behind it. It also stops a ticket from somebody else's
// flow signing this customer into that person's account.
type appTicket struct {
	Slug        string    `json:"slug"`
	Code        string    `json:"code"`
	State       string    `json:"state"`
	DeviceID    string    `json:"deviceId,omitempty"`
	Verifier    string    `json:"verifier"`
	Nonce       string    `json:"nonce"`
	RedirectURL string    `json:"redirectUrl"`
	Challenge   string    `json:"challenge"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// startAppOIDC begins a provider sign-in for the native app. It is a route of
// its own, so a browser link can never be turned into an app flow by accident.
func (handlers *AccountHandlers) startAppOIDC(writer http.ResponseWriter, request *http.Request) {
	challenge := request.URL.Query().Get("challenge")
	if !appChallengePattern.MatchString(challenge) {
		writeProblem(
			writer, request, http.StatusBadRequest,
			"invalid_challenge", "The challenge must be a base64url SHA-256 digest",
		)
		return
	}
	handlers.beginOIDCFlow(writer, request, accountFlowState{AppChallenge: challenge})
}

// returnToApp answers the callback of a flow the app started.
func (handlers *AccountHandlers) returnToApp(
	writer http.ResponseWriter, request *http.Request, flow accountFlowState,
) {
	query := request.URL.Query()
	ticket, err := handlers.sealAppTicket(appTicket{
		Slug: flow.Slug, Code: query.Get("code"), State: query.Get("state"), DeviceID: query.Get("device_id"),
		Verifier: flow.Verifier, Nonce: flow.Nonce, RedirectURL: handlers.oidcRedirectURL(request, flow.Slug),
		Challenge: flow.AppChallenge, ExpiresAt: time.Now().Add(appTicketTTL),
	})
	if err != nil {
		logRequestError(handlers.logger, request, "customer app ticket could not be sealed", "slug", flow.Slug, "error", err)
		redirectToApp(writer, request, "error", "sign_in_failed")
		return
	}
	redirectToApp(writer, request, "ticket", ticket)
}

func redirectToApp(writer http.ResponseWriter, request *http.Request, key, value string) {
	// The address is a credential until it is redeemed.
	writer.Header().Set("Cache-Control", "no-store")
	http.Redirect(writer, request, appSignInURL+"?"+url.Values{key: {value}}.Encode(), http.StatusFound)
}

// completeAppSignIn redeems a ticket and opens the app's session.
func (handlers *AccountHandlers) completeAppSignIn(writer http.ResponseWriter, request *http.Request) {
	if !handlers.ready(writer, request) {
		return
	}
	var body struct {
		Ticket   string `json:"ticket"`
		Verifier string `json:"verifier"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	ticket, err := handlers.openAppTicket(body.Ticket)
	if err != nil || !ticket.redeemableWith(body.Verifier, time.Now()) {
		writeProblem(writer, request, http.StatusUnauthorized, "sign_in_expired", "That sign-in is no longer valid")
		return
	}
	ctx := customerauthpg.WithOIDCCallback(request.Context(), customerauthpg.OIDCCallback{
		DeviceID: ticket.DeviceID, State: ticket.State,
	})
	result, err := handlers.auth.CompleteOIDCSignIn(
		ctx, ticket.Slug, ticket.Code, ticket.Verifier, ticket.Nonce, ticket.RedirectURL,
		handlers.requestContext(request),
	)
	switch {
	case errors.Is(err, customerauth.ErrUnverifiedEmail):
		writeProblem(
			writer, request, http.StatusForbidden,
			"unverified_email", "The provider has not verified that e-mail address",
		)
		return
	case errors.Is(err, customerauthpg.ErrOIDCDisabled):
		writeProblem(writer, request, http.StatusNotFound, "method_unavailable", "That provider is not available")
		return
	}
	handlers.finishSignIn(writer, request, result, err)
}

// redeemableWith reports whether the holder of verifier started the flow this
// ticket came from, and did so recently enough.
func (ticket appTicket) redeemableWith(verifier string, now time.Time) bool {
	if verifier == "" || ticket.Challenge == "" || !now.Before(ticket.ExpiresAt) {
		return false
	}
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	return subtle.ConstantTimeCompare([]byte(challenge), []byte(ticket.Challenge)) == 1
}

func (handlers *AccountHandlers) sealAppTicket(ticket appTicket) (string, error) {
	encoded, err := json.Marshal(ticket)
	if err != nil {
		return "", err
	}
	sealed, err := handlers.auth.SealAppTicket(encoded)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (handlers *AccountHandlers) openAppTicket(value string) (appTicket, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return appTicket{}, err
	}
	opened, err := handlers.auth.OpenAppTicket(raw)
	if err != nil {
		return appTicket{}, err
	}
	var ticket appTicket
	err = json.Unmarshal(opened, &ticket)
	return ticket, err
}

// mountAppAuth registers the routes a native app signs in through.
func (handlers *AccountHandlers) mountAppAuth(account chi.Router) {
	account.Get("/auth/oidc/{slug}/app", handlers.startAppOIDC)
	account.With(requireSameOriginJSON).Post("/auth/app", handlers.completeAppSignIn)
}
