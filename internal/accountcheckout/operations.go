package accountcheckout

import (
	"time"

	"github.com/omniflow/omniflow/internal/commerce"
)

// The lifecycle rule lives in internal/commerce, where order creation enforces
// it for every caller. These names keep the storefront's vocabulary — and the
// bot, which renders through this package — pointing at that one rule rather
// than a copy of it.
type (
	// OperationContext is commerce.OperationContext.
	OperationContext = commerce.OperationContext
	// HeldPlan is commerce.HeldPlan.
	HeldPlan = commerce.HeldPlan
	// PlanPricing is commerce.PlanPricing.
	PlanPricing = commerce.PlanPricing
)

// OfferedOperations decides which lifecycle actions a catalogue row offers. It
// is commerce.OfferedOperations: the catalogue renders exactly what order
// creation will accept.
func OfferedOperations(plan PlanPricing, state OperationContext) []string {
	return commerce.OfferedOperations(plan, state)
}

// TargetLive reports whether a subscription target carries an entitlement that
// is still in force, which is what a `purchase` must never be aimed at: a
// purchase schedules from now and supersedes what is there, so buying "again"
// onto a live subscription would throw the remaining time away. It is the same
// predicate order creation refuses such a purchase with.
func TargetLive(target SubscriptionTarget, now time.Time) bool {
	return commerce.EntitlementLive(target.Status, target.EndsAt, now)
}

// EmptySlot is the subscription a purchase fills instead of opening a new one,
// or "" when there is none: the lowest slot with nothing in force on it — an
// unpaid order's leftover or a subscription that has run out.
//
// A purchase that asks for "a new subscription" while such a slot exists is
// put there. Filling it gives the customer everything a new slot would, and
// keeps the Remnawave user and the access link their apps already refresh: a
// customer whose subscription lapsed and who bought again used to get a
// second subscription with a new link, while every device kept polling the old
// one and reported it expired. A new slot is opened only when every
// subscription the customer holds still has time left.
func EmptySlot(targets []SubscriptionTarget, now time.Time) string {
	for _, target := range targets {
		if !TargetLive(target, now) {
			return target.ID
		}
	}
	return ""
}
