//go:build integration

package integrationtest

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/payments"
	"github.com/omniflow/omniflow/internal/paymentservice"
)

// acceptingProvider accepts a refund without completing it, says later how it
// ended, and also reports refunds by webhook.
type acceptingProvider struct {
	reversingProvider
	partial bool
	polled  string
}

func (provider *acceptingProvider) Capabilities() payments.Capabilities {
	return payments.Capabilities{Webhooks: true, Refunds: true, PartialRefund: provider.partial}
}

func (provider *acceptingProvider) Refund(_ context.Context, request payments.RefundRequest) (payments.Refund, error) {
	return payments.Refund{ProviderReference: "re-" + request.IdempotencyKey, Status: "pending", Amount: request.Amount}, nil
}

func (provider *acceptingProvider) PollRefund(_ context.Context, reference string) (payments.Refund, error) {
	return payments.Refund{ProviderReference: reference, Status: provider.polled}, nil
}

func newAcceptingProvider() *acceptingProvider {
	return &acceptingProvider{
		reversingProvider: reversingProvider{hostedStubProvider: hostedStubProvider{name: "yookassa", currency: "RUB"}},
		partial:           true, polled: "pending",
	}
}

// refundState reads an order's state, what it has returned, and how many
// refund movements the ledger holds.
func (harness *harness) refundState(ctx context.Context, t *testing.T, orderID string) (string, int64, int) {
	t.Helper()
	var state string
	var refunded int64
	var posted int
	if err := harness.pool.QueryRow(ctx, `SELECT o.state, o.refunded_minor,
		(SELECT count(*) FROM ledger_transactions l JOIN refunds r ON r.id::text = l.reference_id
		   JOIN payment_intents i ON i.id = r.payment_intent_id
		 WHERE l.type = 'refund' AND l.reference_type = 'refund' AND i.order_id = o.id)
		FROM orders o WHERE o.id = $1::uuid`, orderID).Scan(&state, &refunded, &posted); err != nil {
		t.Fatalf("read order: %v", err)
	}
	return state, refunded, posted
}

// A refund the provider only accepted completes when a later poll says so,
// and one it cancels frees the amount it had reserved.
func TestAnAcceptedRefundCompletesWhenTheProviderConfirmsIt(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	provider := newAcceptingProvider()
	service := paymentservice.New(harness.pool, store, provider)
	orderID, _ := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), "refund-accepted")
	whole := commerce.Money{Amount: 25000, Currency: "RUB"}

	due := func() {
		t.Helper()
		if _, err := harness.pool.Exec(ctx, `UPDATE refunds SET updated_at = now() - interval '11 minutes'`); err != nil {
			t.Fatal(err)
		}
		if err := service.ReconcilePass(ctx); err != nil {
			t.Fatalf("reconcile pass: %v", err)
		}
	}
	first, err := service.RefundOrder(ctx, orderID, "refund-accepted-1", whole, "customer asked")
	if err != nil || first.Status != "pending" {
		t.Fatalf("refund = %+v, %v", first, err)
	}
	due()
	if state, _, posted := harness.refundState(ctx, t, orderID); state == "refunded" || posted != 0 {
		t.Fatalf("an unconfirmed refund moved the order: %s, %d", state, posted)
	}
	if _, err = service.RefundOrder(ctx, orderID, "refund-accepted-2", whole, "again"); !errors.Is(err, paymentservice.ErrNothingToRefund) {
		t.Fatalf("a second refund while one is waiting: %v", err)
	}
	provider.polled = "cancelled"
	due()
	if _, err = service.RefundOrder(ctx, orderID, "refund-accepted-3", whole, "again"); err != nil {
		t.Fatalf("a cancelled refund still holds the amount: %v", err)
	}
	provider.polled = "succeeded"
	due()
	due()
	if state, refunded, posted := harness.refundState(ctx, t, orderID); state != "refunded" || refunded != 25000 || posted != 1 {
		t.Fatalf("after the confirmation: %s, %d, %d movements", state, refunded, posted)
	}
}

// The provider's own notification settles the refund it had accepted, instead
// of being taken for one already accounted for.
func TestAProviderReportSettlesAnAcceptedRefund(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	service := paymentservice.New(harness.pool, store, newAcceptingProvider())
	orderID, _ := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), "refund-reported")
	if _, err := service.RefundOrder(ctx, orderID, "refund-reported-1", commerce.Money{Amount: 10000, Currency: "RUB"}, "part"); err != nil {
		t.Fatalf("refund: %v", err)
	}
	// 15000 in all: the 10000 asked for here and 5000 made in the dashboard.
	for _, body := range []string{"refunded:refund-reported-payment:15000", "refunded:refund-reported-payment:015000"} {
		if _, err := service.HandleWebhook(ctx, "yookassa", http.Header{}, []byte(body)); err != nil {
			t.Fatalf("report: %v", err)
		}
	}
	if state, refunded, posted := harness.refundState(ctx, t, orderID); state != "partially_refunded" || refunded != 15000 || posted != 2 {
		t.Fatalf("after the report: %s, %d, %d movements", state, refunded, posted)
	}
}

// A refund row whose ledger movement was lost — the process stopped between
// the two — is posted by the next report of it, and by the periodic pass when
// no report comes.
func TestARefundThatNeverReachedTheLedgerIsPostedLater(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	service := paymentservice.New(harness.pool, store, newAcceptingProvider())
	for _, testCase := range []struct {
		code   string
		finish func() error
	}{
		{"unposted-report", func() error {
			_, err := service.HandleWebhook(ctx, "yookassa", http.Header{}, []byte("refunded:unposted-report-payment:25000"))
			return err
		}},
		{"unposted-pass", func() error { return service.ReconcilePass(ctx) }},
	} {
		orderID, intentID := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), testCase.code)
		if _, err := harness.pool.Exec(ctx, `INSERT INTO refunds
			(payment_intent_id, status, amount_minor, currency, reason, idempotency_key, updated_at)
			VALUES ($1::uuid, 'succeeded', 25000, 'RUB', 'provider_refund', 'provider_refund:25000', now() - interval '5 minutes')`, intentID); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := testCase.finish(); err != nil {
				t.Fatalf("%s: %v", testCase.code, err)
			}
		}
		if state, refunded, posted := harness.refundState(ctx, t, orderID); state != "refunded" || refunded != 25000 || posted != 1 {
			t.Fatalf("%s: %s, %d, %d movements", testCase.code, state, refunded, posted)
		}
	}
}

// A provider that can only return the whole payment is never asked for part of
// it: it would return everything while Omniflow recorded a part.
func TestAPartialRefundIsRefusedWhereTheProviderReturnsTheWhole(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	provider := newAcceptingProvider()
	provider.partial = false
	service := paymentservice.New(harness.pool, store, provider)
	orderID, _ := harness.paidThroughYooKassa(ctx, t, store, harness.customer(ctx, t), "refund-whole")
	if _, err := service.RefundOrder(ctx, orderID, "refund-whole-1", commerce.Money{Amount: 100, Currency: "RUB"}, "part"); !errors.Is(err, paymentservice.ErrPartialRefund) {
		t.Fatalf("partial refund: %v", err)
	}
	if _, err := service.RefundOrder(ctx, orderID, "refund-whole-2", commerce.Money{Amount: 25000, Currency: "RUB"}, "whole"); err != nil {
		t.Fatalf("whole refund: %v", err)
	}
}
