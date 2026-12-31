//go:build integration

package integrationtest

import (
	"context"
	"testing"
)

// TestBotDoubleTapOpensOneTopUp taps the same top-up button twice on the same
// message. The order key used to be minted per call, so every arrival that got
// past the callback claim was a new order — and the claim was keyed on the
// callback identifier, which differs for every tap. The key is now the tap's,
// so both arrivals reach the one order. A tap on another message is a new
// top-up.
func TestBotDoubleTapOpensOneTopUp(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	flow := newBotFlow(ctx, t, harness)
	const account = int64(705001)
	customerID := flow.customerOf(ctx, t, account)

	flow.tap(ctx, account, 60, "act:topup-pm:manual:50000")
	flow.tap(ctx, account, 60, "act:topup-pm:manual:50000")
	var orders int
	if err := harness.pool.QueryRow(ctx, `SELECT count(*)::integer FROM orders
		WHERE user_id = $1::uuid AND operation = 'topup'`, customerID).Scan(&orders); err != nil {
		t.Fatalf("count top-ups: %v", err)
	}
	if orders != 1 {
		t.Fatalf("a double tap opened %d top-up orders, want 1", orders)
	}

	flow.tap(ctx, account, 61, "act:topup-pm:manual:50000")
	if err := harness.pool.QueryRow(ctx, `SELECT count(*)::integer FROM orders
		WHERE user_id = $1::uuid AND operation = 'topup'`, customerID).Scan(&orders); err != nil {
		t.Fatalf("count top-ups: %v", err)
	}
	if orders != 2 {
		t.Fatalf("a tap on another message reached the first order: %d orders, want 2", orders)
	}
}

// TestBotTapAfterACancelledTopUpOpensANewOne cancels a top-up and taps the same
// button on the same message again. The tap's key still named the cancelled
// order, so the payment was refused with "order does not require an external
// payment" until the key's window passed. A closed order now releases the key,
// and a double tap after the cancellation still opens one order.
func TestBotTapAfterACancelledTopUpOpensANewOne(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	flow := newBotFlow(ctx, t, harness)
	const account = int64(705002)
	customerID := flow.customerOf(ctx, t, account)
	topUps := func() (pending, closed, payments int, latest string) {
		t.Helper()
		if err := harness.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE o.state = 'pending')::integer,
			count(*) FILTER (WHERE o.state IN ('cancelled', 'expired'))::integer,
			count(p.id)::integer,
			COALESCE((array_agg(o.id::text ORDER BY o.created_at DESC))[1], '')
			FROM orders o LEFT JOIN payment_intents p ON p.order_id = o.id
			WHERE o.user_id = $1::uuid AND o.operation = 'topup'`, customerID).Scan(&pending, &closed, &payments, &latest); err != nil {
			t.Fatalf("read top-ups: %v", err)
		}
		return pending, closed, payments, latest
	}

	const button = "act:topup-pm:manual:50000"
	flow.tap(ctx, account, 62, button)
	_, _, _, first := topUps()
	for round := 1; round <= 2; round++ {
		_, _, _, current := topUps()
		if err := flow.commerce.CancelOrder(ctx, customerID, current); err != nil {
			t.Fatalf("cancel round %d: %v", round, err)
		}
		flow.tap(ctx, account, 62, button)
		flow.tap(ctx, account, 62, button)
		pending, closed, payments, latest := topUps()
		if pending != 1 || closed != round || payments != round+1 {
			t.Fatalf("round %d: %d pending, %d closed, %d payments; want 1, %d, %d", round, pending, closed, payments, round, round+1)
		}
		if latest == first {
			t.Fatalf("round %d reached the first cancelled order", round)
		}
	}
}

// TestNextOrderKeyMovesOnlyPastClosedOrders pins what releases a key: an order
// that closed unpaid, under any caller's prefix. A pending or paid order, a
// longer key ending differently, and another customer's order do not.
func TestNextOrderKeyMovesOnlyPastClosedOrders(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	customerID, other := harness.customer(ctx, t), harness.customer(ctx, t)
	order := func(owner, key, state string) {
		t.Helper()
		if _, err := harness.pool.Exec(ctx, `INSERT INTO orders
			(user_id, state, operation, currency, subtotal_minor, external_minor, idempotency_key)
			VALUES ($1::uuid, $2, 'topup', 'RUB', 10000, 10000, $3)`, owner, state, key); err != nil {
			t.Fatalf("insert order %s: %v", key, err)
		}
	}
	want := func(key, expected string) {
		t.Helper()
		got, err := store.NextOrderKey(ctx, customerID, key)
		if err != nil || got != expected {
			t.Fatalf("NextOrderKey(%q) = %q, %v; want %q", key, got, err, expected)
		}
	}

	order(customerID, "tap-pending", "pending")
	order(customerID, "tap-paid", "paid")
	order(other, "tap-other", "cancelled")
	order(customerID, "goods:stars:r:500", "cancelled")
	want("tap-pending", "tap-pending")
	want("tap-paid", "tap-paid")
	want("tap-other", "tap-other")
	want("goods:stars:r:50", "goods:stars:r:50")
	want("goods:stars:r:500", "goods:stars:r:500:again:1")

	order(customerID, "bot-reset:tap-a", "expired")
	want("tap-a", "tap-a:again:1")
	order(customerID, "bot-reset:tap-a:again:1", "cancelled")
	want("tap-a", "tap-a:again:2")
}
