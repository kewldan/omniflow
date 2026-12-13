package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAppTicketNeedsTheVerifierThatStartedIt(t *testing.T) {
	const verifier = "a-verifier-only-the-app-knows"
	digest := sha256.Sum256([]byte(verifier))
	now := time.Now()
	ticket := appTicket{
		Challenge: base64.RawURLEncoding.EncodeToString(digest[:]), ExpiresAt: now.Add(time.Minute),
	}
	cases := []struct {
		name     string
		ticket   appTicket
		verifier string
		at       time.Time
		want     bool
	}{
		{"the app that started it", ticket, verifier, now, true},
		{"another app", ticket, "a-guess", now, false},
		{"no verifier", ticket, "", now, false},
		{"the challenge itself", ticket, ticket.Challenge, now, false},
		{"too late", ticket, verifier, ticket.ExpiresAt, false},
		{"no challenge", appTicket{ExpiresAt: now.Add(time.Minute)}, verifier, now, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.ticket.redeemableWith(testCase.verifier, testCase.at); got != testCase.want {
				t.Fatalf("redeemable = %v, want %v", got, testCase.want)
			}
		})
	}
}

// A flow without a usable challenge could never be redeemed, so it must not
// start.
func TestAppSignInRefusesAMalformedChallenge(t *testing.T) {
	router := newAccountRouter()
	for _, challenge := range []string{"", "short", "plain+base64/with=padding+and/forty-four+chars="} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/v1/account/auth/oidc/acme/app", nil)
		query := request.URL.Query()
		query.Set("challenge", challenge)
		request.URL.RawQuery = query.Encode()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("challenge %q answered %d, want 400", challenge, recorder.Code)
		}
	}
}

// Redeeming opens a session, so it is guarded against login CSRF like every
// other session-opening POST.
func TestAppSignInRefusesACrossSitePost(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/account/auth/app", nil)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	newAccountRouter().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("answered %d, want 403", recorder.Code)
	}
}
