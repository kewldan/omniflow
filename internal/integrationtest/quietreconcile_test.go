//go:build integration

package integrationtest

import (
	"context"
	"testing"

	"github.com/omniflow/omniflow/internal/fulfillment"
)

// TestAReconcileThatChangedNothingLeavesNoRow pins what the fifteen-minute
// sweep keeps: a pass that found Remnawave as desired leaves neither an
// operation nor a history row, while one that corrected something is kept
// with its history.
func TestAReconcileThatChangedNothingLeavesNoRow(t *testing.T) {
	harness := newHarness(t)
	ctx := context.Background()
	store := harness.commerceStore(t, testOptions())
	customerID := harness.customer(ctx, t)
	orderID, createID := harness.freeOrder(ctx, t, store, customerID, "quiet-plan")
	panel := newMemoryRemnawave()
	worker := fulfillment.NewWorker(harness.pool, panel)
	if err := runFulfillment(ctx, worker, createID); err != nil {
		t.Fatalf("create: %v", err)
	}

	reconcile := func() string {
		t.Helper()
		if _, err := harness.pool.Exec(ctx, `UPDATE entitlements SET reconciled_at = NULL WHERE order_id = $1::uuid`, orderID); err != nil {
			t.Fatalf("make the entitlement due: %v", err)
		}
		inserter := &recordingInserter{}
		if err := fulfillment.NewScheduler(harness.pool, inserter).Schedule(ctx); err != nil {
			t.Fatalf("schedule: %v", err)
		}
		if len(inserter.operations) != 1 {
			t.Fatalf("expected one reconcile, queued %v", inserter.operations)
		}
		if err := runFulfillment(ctx, worker, inserter.operations[0]); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		return inserter.operations[0]
	}
	rows := func(operationID string) (operations, history int) {
		t.Helper()
		if err := harness.pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM fulfillment_operations WHERE id = $1::uuid),
			(SELECT count(*) FROM fulfillment_history WHERE operation_id = $1::uuid)`, operationID).Scan(&operations, &history); err != nil {
			t.Fatalf("count rows: %v", err)
		}
		return operations, history
	}

	quiet := reconcile()
	if operations, history := rows(quiet); operations != 0 || history != 0 {
		t.Fatalf("a reconcile that changed nothing kept %d operation and %d history rows", operations, history)
	}
	var reconciled bool
	if err := harness.pool.QueryRow(ctx, `SELECT reconciled_at IS NOT NULL FROM entitlements WHERE order_id = $1::uuid`, orderID).Scan(&reconciled); err != nil || !reconciled {
		t.Fatalf("the quiet reconcile must still stamp reconciled_at: %v %v", reconciled, err)
	}

	// Somebody disabled the user in the panel: the next pass corrects it, and
	// that correction is worth keeping.
	var remoteID int64
	if err := harness.pool.QueryRow(ctx, `SELECT remnawave_user_id FROM entitlements WHERE order_id = $1::uuid`, orderID).Scan(&remoteID); err != nil {
		t.Fatalf("read remote user: %v", err)
	}
	if err := panel.setStatus(remoteID, "DISABLED"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	corrected := reconcile()
	if operations, history := rows(corrected); operations != 1 || history != 1 {
		t.Fatalf("a reconcile that found drift kept %d operation and %d history rows, want 1 and 1", operations, history)
	}
}
