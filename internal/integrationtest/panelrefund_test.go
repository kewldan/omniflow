//go:build integration

package integrationtest

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/omniflow/omniflow/internal/adminauthpg"
	"github.com/omniflow/omniflow/internal/fulfillment"
	apihttp "github.com/omniflow/omniflow/internal/httpapi"
	"github.com/omniflow/omniflow/internal/panelpg"
	"github.com/omniflow/omniflow/internal/payments"
	"github.com/omniflow/omniflow/internal/paymentservice"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// panelClient is a signed-in owner's browser, as far as the API can tell.
func (harness *harness) panelClient(ctx context.Context, t *testing.T, paymentsService *paymentservice.Service) func(path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	auth := newPasskeyService(t, harness)
	bootstrapOwner(t, ctx, auth)
	session, err := auth.Authenticate(ctx, "owner@example.com", "correct horse battery staple", adminauthpg.RequestContext{})
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	operations, err := panelpg.New(harness.pool, operationsKey, panelpg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := river.NewClient[pgx.Tx](riverpgxv5.New(harness.pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	apihttp.NewAdminHandlers(apihttp.AdminOptions{
		Service: auth, Operations: operations, Payments: paymentsService,
		Fulfillment: fulfillment.NewService(harness.pool, jobs), Logger: slog.New(slog.DiscardHandler),
	}).Mount(router)
	return func(path, body string, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Token", session.CSRFToken)
		request.Header.Set("X-Operator-Reason", url.PathEscape("integration test"))
		request.AddCookie(&http.Cookie{Name: "omniflow_admin", Value: session.Token})
		for name, value := range headers {
			request.Header.Set(name, value)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
}

// The panel's refund button returns the money through the provider, once for
// one submission, and says so plainly when the provider cannot.
func TestThePanelRefundReachesTheProvider(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	provider := &refundingProvider{answer: func(request payments.RefundRequest) (payments.Refund, error) {
		return payments.Refund{ProviderReference: "yk-panel", Status: "succeeded", Amount: request.Amount}, nil
	}}
	post := harness.panelClient(ctx, t, paymentservice.New(harness.pool, store, provider))
	orderID, _ := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), "panel-refund")
	path, body := "/v1/panel/finance/orders/"+orderID+"/refund", `{"amountMinor":25000,"currency":"RUB"}`

	if response := post(path, body, nil); response.Code != http.StatusBadRequest || provider.requests != 0 {
		t.Fatalf("without a key: %d %s", response.Code, response.Body)
	}
	for range 2 {
		if response := post(path, body, map[string]string{"Idempotency-Key": "panel-refund-key-1"}); response.Code != http.StatusOK {
			t.Fatalf("refund: %d %s", response.Code, response.Body)
		}
	}
	if state, refunded, posted := harness.refundState(ctx, t, orderID); state != "refunded" || refunded != 25000 || posted != 1 || provider.requests != 1 {
		t.Fatalf("after the refund: %s, %d, %d movements, %d requests", state, refunded, posted, provider.requests)
	}
	provider.answer = func(payments.RefundRequest) (payments.Refund, error) {
		return payments.Refund{}, payments.ErrUnsupported
	}
	other, _ := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), "panel-unsupported")
	response := post("/v1/panel/finance/orders/"+other+"/refund", body, map[string]string{"Idempotency-Key": "panel-refund-key-2"})
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "refund_unsupported") {
		t.Fatalf("unsupported: %d %s", response.Code, response.Body)
	}
}

// Suspending a customer disables their running subscriptions when asked, from
// the card and from the list, and only then.
func TestSuspendingACustomerCanEndTheirAccess(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	post := harness.panelClient(ctx, t, nil)
	disabled := func(orderID string) int {
		t.Helper()
		var count int
		if err := harness.pool.QueryRow(ctx, `SELECT count(*) FROM fulfillment_operations f
			JOIN entitlements e ON e.id = f.entitlement_id WHERE e.order_id = $1::uuid AND f.operation = 'disable'`, orderID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	for _, testCase := range []struct {
		code, path, body string
		want             int
	}{
		{"suspend-only", "/v1/panel/customers/%s/status", `{"status":"suspended"}`, 0},
		{"suspend-annul", "/v1/panel/customers/%s/status", `{"status":"suspended","annulSubscriptions":true}`, 1},
		{"list-annul", "/v1/panel/moderation/bans", `{"ids":["%s"],"reason":"fraud","annulSubscriptions":true}`, 1},
	} {
		customerID := harness.customer(ctx, t)
		orderID, _ := harness.paidThroughYooKassa(ctx, t, store, customerID, testCase.code)
		response := post(strings.ReplaceAll(testCase.path, "%s", customerID), strings.ReplaceAll(testCase.body, "%s", customerID), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", testCase.code, response.Code, response.Body)
		}
		var status string
		if err := harness.pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1::uuid`, customerID).Scan(&status); err != nil || status != "suspended" {
			t.Fatalf("%s: status %q, %v", testCase.code, status, err)
		}
		if got := disabled(orderID); got != testCase.want {
			t.Fatalf("%s: %d disable operations, want %d", testCase.code, got, testCase.want)
		}
	}
}
