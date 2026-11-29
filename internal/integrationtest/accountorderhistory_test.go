//go:build integration

package integrationtest

import (
	"context"
	"testing"

	"github.com/omniflow/omniflow/internal/accountcheckout"
)

// An order says how long a period it bought and whether it was bought here at
// all. A subscription brought in from another system is recorded as an order
// too, and the history used to list it as a purchase for nothing.
func TestAnOrderSaysItsPeriodAndWhetherItWasImported(t *testing.T) {
	harness := newHarness(t)
	ctx := context.Background()
	store := harness.commerceStore(t, testOptions())
	service := newAccountCheckout(t, harness, store)
	planVersionID := harness.catalog(ctx, t, "period-plan", 34900)
	customerID := harness.customer(ctx, t)

	orderID, err := service.Confirm(ctx, openSession(ctx, t, service, customerID, planVersionID, "purchase"))
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	var wantDays int
	if err = harness.pool.QueryRow(ctx, `SELECT ((snapshot ->> 'durationSeconds')::bigint / 86400)::int
		FROM order_lines WHERE order_id = $1::uuid`, orderID).Scan(&wantDays); err != nil {
		t.Fatalf("read the order line: %v", err)
	}
	orders, err := service.Orders(ctx, customerID, "en", accountcheckout.Cursor{}, 10)
	if err != nil {
		t.Fatalf("list orders: %v", err)
	}
	if len(orders) != 1 || wantDays == 0 || orders[0].PeriodDays != wantDays || orders[0].Imported {
		t.Fatalf("orders = %+v, want one bought here for %d days", orders, wantDays)
	}

	if _, err = harness.pool.Exec(ctx, `UPDATE order_lines
		SET snapshot = snapshot || '{"source": "bedolaga", "planKind": "one_time"}'::jsonb
		WHERE order_id = $1::uuid`, orderID); err != nil {
		t.Fatalf("mark the line as imported: %v", err)
	}
	order, _, err := service.Order(ctx, customerID, orderID, "en")
	if err != nil {
		t.Fatalf("read order: %v", err)
	}
	if !order.Imported || order.PlanKind != "one_time" || order.PeriodDays != wantDays {
		t.Fatalf("order = %+v, want it imported with its period kept", order)
	}
}
