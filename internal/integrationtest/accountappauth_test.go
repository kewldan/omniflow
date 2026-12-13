//go:build integration

package integrationtest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/omniflow/omniflow/internal/customerauthpg"
)

// appSignIn drives the native app's provider sign-in through the real routes:
// the browser's half and the app's half share nothing but the ticket.
type appSignIn struct {
	t       *testing.T
	handler http.Handler
}

func (flow appSignIn) send(request *http.Request) *http.Response {
	flow.t.Helper()
	recorder := httptest.NewRecorder()
	flow.handler.ServeHTTP(recorder, request)
	return recorder.Result()
}

// begin opens the provider in the browser and returns the flow cookie and the
// authorization request the provider would receive.
func (flow appSignIn) begin(verifier string) (*http.Cookie, url.Values) {
	flow.t.Helper()
	digest := sha256.Sum256([]byte(verifier))
	response := flow.send(httptest.NewRequest(http.MethodGet,
		"https://vpn.test/v1/account/auth/oidc/corp/app?challenge="+
			base64.RawURLEncoding.EncodeToString(digest[:]), nil))
	if response.StatusCode != http.StatusFound || len(response.Cookies()) != 1 {
		flow.t.Fatalf("start answered %d with %d cookies", response.StatusCode, len(response.Cookies()))
	}
	location, err := response.Location()
	if err != nil {
		flow.t.Fatalf("start location: %v", err)
	}
	return response.Cookies()[0], location.Query()
}

// callback returns from the provider and reports where the browser is sent.
func (flow appSignIn) callback(cookie *http.Cookie, query url.Values) *url.URL {
	flow.t.Helper()
	request := httptest.NewRequest(http.MethodGet,
		"https://vpn.test/v1/account/auth/oidc/corp/callback?"+query.Encode(), nil)
	request.AddCookie(cookie)
	response := flow.send(request)
	for _, set := range response.Cookies() {
		if strings.Contains(set.Name, "omniflow_account") && set.Value != "" {
			flow.t.Fatal("the app's flow opened a session in the browser")
		}
	}
	location, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		flow.t.Fatalf("callback location: %v", err)
	}
	return location
}

func (flow appSignIn) redeem(ticket, verifier string) *http.Response {
	flow.t.Helper()
	body, _ := json.Marshal(map[string]string{"ticket": ticket, "verifier": verifier})
	request := httptest.NewRequest(http.MethodPost, "https://vpn.test/v1/account/auth/app",
		strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Omniflow/1.0 (Android)")
	request.Header.Set("Accept-Language", "ru")
	return flow.send(request)
}

func TestNativeAppSignsInThroughAProvider(t *testing.T) {
	harness := newHarness(t)
	issuer := newFakeIssuer(t, "omniflow-account")
	service, err := customerauthpg.New(harness.pool, adminTestKey, customerauthpg.Options{
		PublicURL: "https://vpn.test", HTTPClient: trustingClient(issuer),
	})
	if err != nil {
		t.Fatalf("build customer service: %v", err)
	}
	ctx := context.Background()
	provider := customerauthpg.SaveOIDCProviderInput{
		Slug: "corp", DisplayName: "Corp", Issuer: issuer.server.URL, DiscoveryURL: issuer.server.URL,
		ClientID: "omniflow-account", ClientSecret: "client-secret", Enabled: true,
		RequireVerifiedEmail: true, AllowAutoProvision: true,
	}
	if _, err = service.SaveOIDCProvider(ctx, provider); err != nil {
		t.Fatalf("save provider: %v", err)
	}
	flow := appSignIn{t: t, handler: mountAccount(newAccountHandlersForTest(service))}
	sessions := func() (count int) {
		t.Helper()
		if scanErr := harness.pool.QueryRow(ctx, `SELECT count(*) FROM customer_sessions`).Scan(&count); scanErr != nil {
			t.Fatalf("count sessions: %v", scanErr)
		}
		return count
	}

	// The provider declining is told to the app, not to the website.
	cookie, sent := flow.begin("verifier-0")
	if location := flow.callback(cookie, url.Values{
		"state": {sent.Get("state")}, "error": {"access_denied"},
	}); location.String() != "omniflow://sign-in?error=sign_in_denied" {
		t.Fatalf("a refusal went to %s", location)
	}

	// An answer with a forged state never becomes a ticket.
	cookie, _ = flow.begin("verifier-0")
	if location := flow.callback(cookie, url.Values{
		"state": {"forged"}, "code": {"app-customer|n"},
	}); location.Query().Get("ticket") != "" {
		t.Fatal("a forged state produced a ticket")
	}

	cookie, sent = flow.begin("verifier-1")
	location := flow.callback(cookie, url.Values{
		"state": {sent.Get("state")}, "code": {"app-customer|" + sent.Get("nonce")},
	})
	ticket := location.Query().Get("ticket")
	if location.Scheme != "omniflow" || location.Host != "sign-in" || ticket == "" {
		t.Fatalf("the callback went to %s", location.Scheme+"://"+location.Host)
	}
	if sessions() != 0 {
		t.Fatal("the callback opened a session before the app redeemed its ticket")
	}

	// What another app on the device, or a page in the browser, could try.
	for name, attempt := range map[string][2]string{
		"another verifier": {ticket, "verifier-2"},
		"no verifier":      {ticket, ""},
		"a broken ticket":  {ticket[:len(ticket)-2] + "AA", "verifier-1"},
		"the flow cookie":  {cookie.Value, "verifier-1"},
	} {
		if response := flow.redeem(attempt[0], attempt[1]); response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s answered %d, want 401", name, response.StatusCode)
		}
	}
	if sessions() != 0 {
		t.Fatal("a refused ticket opened a session")
	}

	response := flow.redeem(ticket, "verifier-1")
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("redeeming answered %d with %d cookies", response.StatusCode, len(response.Cookies()))
	}
	principal, err := service.Resolve(ctx, response.Cookies()[0].Value)
	if err != nil {
		t.Fatalf("resolve the app's session: %v", err)
	}
	// The provider names no language, so the app's decides.
	if principal.Customer.Locale != "ru" {
		t.Fatalf("the new customer's locale is %q, want the app's", principal.Customer.Locale)
	}
	var agent, authProvider string
	if err = harness.pool.QueryRow(ctx,
		`SELECT user_agent, auth_provider FROM customer_sessions WHERE id = $1`, principal.SessionID).
		Scan(&agent, &authProvider); err != nil {
		t.Fatalf("read the session: %v", err)
	}
	if agent != "Omniflow/1.0 (Android)" || authProvider != "corp" {
		t.Fatalf("session recorded agent %q and provider %q", agent, authProvider)
	}

	// The website and the app are one customer, whichever came first.
	again, err := service.CompleteOIDCSignIn(ctx, "corp", "app-customer|web", "verifier", "web",
		"https://vpn.test/v1/account/auth/oidc/corp/callback", customerauthpg.RequestContext{})
	if err != nil || again.Customer.ID != principal.Customer.ID {
		t.Fatalf("the website signed in %s, the app %s: %v", again.Customer.ID, principal.Customer.ID, err)
	}

	// A provider switched off between the two halves completes nothing.
	cookie, sent = flow.begin("verifier-3")
	location = flow.callback(cookie, url.Values{
		"state": {sent.Get("state")}, "code": {"app-customer|" + sent.Get("nonce")},
	})
	provider.Enabled = false
	if _, err = service.SaveOIDCProvider(ctx, provider); err != nil {
		t.Fatalf("disable provider: %v", err)
	}
	if response = flow.redeem(location.Query().Get("ticket"), "verifier-3"); response.StatusCode != http.StatusNotFound {
		t.Fatalf("a disabled provider answered %d, want 404", response.StatusCode)
	}
}
