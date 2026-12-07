package fulfillment

import (
	"testing"

	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/remnawave"
)

// Only a first-attempt reconcile that found nothing to correct leaves no row.
// Anything an operator might need to read later keeps its operation and its
// history.
func TestOnlyAReconcileThatChangedNothingIsDropped(t *testing.T) {
	reconcile := dbgen.FulfillmentOperation{Operation: "reconcile", AttemptCount: 1}
	active := outcome{remote: remnawave.User{Status: "ACTIVE"}}
	if !quietReconcile(reconcile, "active", active) {
		t.Fatal("a reconcile that found the user as desired must leave no row")
	}

	base := int64(1)
	cases := map[string]struct {
		operation dbgen.FulfillmentOperation
		status    string
		result    outcome
	}{
		"another operation":   {dbgen.FulfillmentOperation{Operation: "create", AttemptCount: 1}, "active", active},
		"a retried reconcile": {dbgen.FulfillmentOperation{Operation: "reconcile", AttemptCount: 2}, "active", active},
		"a corrected drift": {reconcile, "active", outcome{remote: remnawave.User{Status: "ACTIVE"},
			drifts: []drift{{kind: "expiry"}}}},
		"a status change":            {reconcile, "active", outcome{remote: remnawave.User{Status: "EXPIRED"}}},
		"a limited access base":      {reconcile, "active", outcome{remote: remnawave.User{Status: "ACTIVE"}, limitedBase: &base}},
		"a paused user found active": {reconcile, "paused", outcome{remote: remnawave.User{Status: "ACTIVE"}}},
	}
	for name, item := range cases {
		if quietReconcile(item.operation, item.status, item.result) {
			t.Errorf("%s must keep its row", name)
		}
	}
	if !quietReconcile(reconcile, "paused", outcome{remote: remnawave.User{Status: "DISABLED"}}) {
		t.Error("a paused entitlement whose user is disabled agrees, and leaves no row")
	}
}
