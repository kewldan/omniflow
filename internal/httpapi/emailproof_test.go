package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"math/bits"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/customerauthpg"
	"github.com/omniflow/omniflow/internal/mailer"
	"github.com/omniflow/omniflow/internal/platform"
	"github.com/valkey-io/valkey-go"
)

type emailProofStub struct{}

func (emailProofStub) SealContact(string, string) ([]byte, []byte, error) { return nil, nil, nil }
func (emailProofStub) Send(context.Context, mailer.Message) error         { return nil }

// A request for a sign-in e-mail is refused without a solved challenge, and one
// solved challenge is good for one request. The address below is not one, so an
// accepted proof shows as 422 before any query runs.
func TestEmailSignInNeedsAProofOnce(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://omniflow:omniflow@127.0.0.1:1/omniflow")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	auth, err := customerauthpg.New(pool, bytes.Repeat([]byte{7}, 32), customerauthpg.Options{
		EmailSignIn: &customerauthpg.EmailSignInOptions{Contacts: emailProofStub{}, Mailer: emailProofStub{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := miniredis.RunT(t)
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{store.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	router := chi.NewRouter()
	NewAccountHandlers(AccountOptions{
		Auth: auth, Limiter: platform.NewRateLimiter(client), Logger: slog.New(slog.DiscardHandler),
	}).Mount(router)

	ask := func(body string) (int, string) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/v1/account/auth/email", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		return recorder.Code, recorder.Body.String()
	}
	refused := func(when string, code int, body string) {
		t.Helper()
		if code != http.StatusForbidden || !strings.Contains(body, "proof_rejected") {
			t.Fatalf("%s: %d %s", when, code, body)
		}
	}
	code, body := ask(`{"email":"nobody"}`)
	refused("without a proof", code, body)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/account/auth/email/challenge", nil))
	var issued struct {
		Challenge string `json:"challenge"`
		Bits      int    `json:"bits"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &issued); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("challenge: %d %s", recorder.Code, recorder.Body)
	}
	number := 0
	for ; ; number++ {
		digest := sha256.Sum256([]byte(issued.Challenge + ":" + strconv.Itoa(number)))
		if bits.LeadingZeros64(binary.BigEndian.Uint64(digest[:8])) >= issued.Bits {
			break
		}
	}
	solved := `{"email":"nobody","proof":{"challenge":"` + issued.Challenge + `","solution":"` + strconv.Itoa(number) + `"}}`
	if code, body = ask(solved); code != http.StatusUnprocessableEntity || !strings.Contains(body, "email_invalid") {
		t.Fatalf("with a proof: %d %s", code, body)
	}
	code, body = ask(solved)
	refused("the same proof again", code, body)
}
