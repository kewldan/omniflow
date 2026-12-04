package commerce

import (
	"encoding/json"
	"errors"
	"math"
)

// EligibilityDiscountCooldownDays is the promotion eligibility key behind "a
// discount at most once in N days": a customer who had any discount in that
// many days — from any promotion, or from a previous bot before a migration —
// cannot redeem this one.
const EligibilityDiscountCooldownDays = "discountCooldownDays"

// MaxDiscountCooldownDays bounds the cooldown at ten years.
const MaxDiscountCooldownDays = 3650

// EligibilityMinimumPeriodDays is the promotion eligibility key behind "only
// when paying for at least N days": a discount meant to move customers to a
// year must not also take the same share off a month.
const EligibilityMinimumPeriodDays = "minimumPeriodDays"

// MaxMinimumPeriodDays bounds the minimum period at the longest period a plan
// can sell.
const MaxMinimumPeriodDays = 3650

// ErrEligibilityInvalid reports an eligibility document the checkout could not
// read. It is refused when the promotion is saved: a value the database cannot
// cast would otherwise fail the eligibility check for every customer.
var ErrEligibilityInvalid = errors.New("invalid promotion eligibility")

// ValidatePromotionEligibility checks the parts of a promotion's eligibility
// document that are read as numbers or flags. Keys it does not know are left
// alone, as the document always allowed.
func ValidatePromotionEligibility(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		return ErrEligibilityInvalid
	}
	if value, ok := document[EligibilityDiscountCooldownDays]; ok {
		days, isNumber := value.(float64)
		if !isNumber || days != math.Trunc(days) || days < 1 || days > MaxDiscountCooldownDays {
			return ErrEligibilityInvalid
		}
	}
	if value, ok := document[EligibilityMinimumPeriodDays]; ok {
		days, isNumber := value.(float64)
		if !isNumber || days != math.Trunc(days) || days < 1 || days > MaxMinimumPeriodDays {
			return ErrEligibilityInvalid
		}
	}
	if value, ok := document["minimumCompletedOrders"]; ok {
		count, isNumber := value.(float64)
		if !isNumber || count != math.Trunc(count) || count < 0 || count > math.MaxInt32 {
			return ErrEligibilityInvalid
		}
	}
	if value, ok := document["newCustomerOnly"]; ok {
		if _, isBool := value.(bool); !isBool {
			return ErrEligibilityInvalid
		}
	}
	return nil
}

// PromotionCoversPeriod reports whether a promotion's eligibility admits an
// order for a period of durationSeconds. A promotion without a minimum period
// covers every period; a document it cannot read covers none, the way the
// customer check refuses one.
func PromotionCoversPeriod(raw []byte, durationSeconds int64) bool {
	if len(raw) == 0 {
		return true
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		return false
	}
	value, ok := document[EligibilityMinimumPeriodDays]
	if !ok {
		return true
	}
	days, isNumber := value.(float64)
	if !isNumber {
		return false
	}
	return durationSeconds >= int64(days)*24*60*60
}

// PromotionMinimumPeriodDays reads the minimum period a promotion asks for,
// or zero when it asks for none.
func PromotionMinimumPeriodDays(raw []byte) int {
	var document map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &document) != nil {
		return 0
	}
	days, _ := document[EligibilityMinimumPeriodDays].(float64)
	if days < 1 || days != math.Trunc(days) {
		return 0
	}
	return int(days)
}
