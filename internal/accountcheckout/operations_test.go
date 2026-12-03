package accountcheckout

import (
	"slices"
	"testing"
	"time"
)

// The single lifecycle rule both surfaces apply, stated as a table.
func TestOfferedOperationsFollowsTheHeldPlanAndItsPrice(t *testing.T) {
	t.Parallel()
	basic := PlanPricing{PlanID: "basic", AmountMinor: 30000, UpgradePolicy: "replace", DowngradePolicy: "at_expiry"}
	same := PlanPricing{PlanID: "basic-twin", AmountMinor: 30000, UpgradePolicy: "replace", DowngradePolicy: "at_expiry"}
	pro := PlanPricing{PlanID: "pro", AmountMinor: 60000, UpgradePolicy: "replace", DowngradePolicy: "at_expiry"}
	lite := PlanPricing{PlanID: "lite", AmountMinor: 15000, UpgradePolicy: "replace", DowngradePolicy: "at_expiry"}
	locked := PlanPricing{PlanID: "locked", AmountMinor: 90000, UpgradePolicy: "forbid", DowngradePolicy: "forbid"}
	mid := PlanPricing{PlanID: "mid", AmountMinor: 45000, UpgradePolicy: "replace", DowngradePolicy: "at_expiry"}

	holdsBasic := OperationContext{Subscriptions: 1, Held: []HeldPlan{{PlanID: "basic", AmountMinor: 30000}}}
	ghost := OperationContext{Subscriptions: 1}
	nobody := OperationContext{}
	multi := OperationContext{
		Subscriptions: 2, AdditionalAllowed: true,
		Held: []HeldPlan{{PlanID: "basic", AmountMinor: 30000}, {PlanID: "pro", AmountMinor: 60000}},
	}

	cases := []struct {
		name  string
		plan  PlanPricing
		state OperationContext
		want  []string
	}{
		{"nobody: purchase", basic, nobody, []string{"purchase"}},
		{"empty slot (unpaid purchase): purchase, not extension", basic, ghost, []string{"purchase"}},
		{"expired entitlement is not held: purchase", basic, OperationContext{Subscriptions: 1}, []string{"purchase"}},
		{"the held plan: extension", basic, holdsBasic, []string{"extension"}},
		{"a dearer plan: upgrade", pro, holdsBasic, []string{"upgrade"}},
		{"a cheaper plan: downgrade", lite, holdsBasic, []string{"downgrade"}},
		{"an equal price: upgrade, not a limit refusal", same, holdsBasic, []string{"upgrade"}},
		{"a plan whose policy forbids both: nothing", locked, holdsBasic, []string{}},
		{"multi: a plan between two held is both, another subscription last", mid, multi, []string{"upgrade", "downgrade", "purchase"}},
		{"multi: the held plan is extension first, another subscription last", basic, multi, []string{"extension", "downgrade", "purchase"}},
		{"multi, one held: keeping it is the main action, another subscription last", basic, OperationContext{
			Subscriptions: 1, AdditionalAllowed: true, Held: holdsBasic.Held,
		}, []string{"extension", "purchase"}},
		{"multi with no room: no purchase", pro, OperationContext{
			Subscriptions: 2, Held: multi.Held,
		}, []string{"extension", "upgrade"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := OfferedOperations(testCase.plan, testCase.state)
			if !slices.Equal(got, testCase.want) {
				t.Fatalf("OfferedOperations = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestTargetLiveJudgesStatusAndEnd(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		target SubscriptionTarget
		want   bool
	}{
		{"no entitlement", SubscriptionTarget{}, false},
		{"expired status", SubscriptionTarget{Status: "expired", EndsAt: now.Add(time.Hour)}, false},
		{"active and running", SubscriptionTarget{Status: "active", EndsAt: now.Add(time.Hour)}, true},
		{"active but past its end", SubscriptionTarget{Status: "active", EndsAt: now.Add(-time.Hour)}, false},
		{"pending, not scheduled yet", SubscriptionTarget{Status: "pending"}, true},
		{"paused", SubscriptionTarget{Status: "paused", EndsAt: now.Add(time.Hour)}, true},
		{"paused past its frozen end", SubscriptionTarget{Status: "paused", EndsAt: now.Add(-time.Hour)}, true},
		{"failed", SubscriptionTarget{Status: "failed"}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := TargetLive(testCase.target, now); got != testCase.want {
				t.Fatalf("TargetLive = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestEmptySlotIsTheLowestSubscriptionWithNothingInForce(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	live := SubscriptionTarget{ID: "live", Status: "active", EndsAt: now.Add(48 * time.Hour)}
	paused := SubscriptionTarget{ID: "paused", Status: "paused", EndsAt: now.Add(-time.Hour)}
	lapsed := SubscriptionTarget{ID: "lapsed", Status: "active", EndsAt: now.Add(-time.Hour)}
	carried := SubscriptionTarget{ID: "carried"}
	cases := []struct {
		name    string
		targets []SubscriptionTarget
		want    string
	}{
		{"nothing held: no slot to fill", nil, ""},
		{"every subscription still running: a new slot", []SubscriptionTarget{live, paused}, ""},
		{"a lapsed subscription is filled", []SubscriptionTarget{live, lapsed}, "lapsed"},
		{"one carried over with no entitlement is filled", []SubscriptionTarget{carried}, "carried"},
		{"the lowest slot wins", []SubscriptionTarget{live, carried, lapsed}, "carried"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := EmptySlot(testCase.targets, now); got != testCase.want {
				t.Fatalf("EmptySlot = %q, want %q", got, testCase.want)
			}
		})
	}
}
