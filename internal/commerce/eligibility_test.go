package commerce

import "testing"

func TestValidatePromotionEligibility(t *testing.T) {
	for raw, valid := range map[string]bool{
		``:                                  true,
		`{}`:                                true,
		`{"discountCooldownDays": 60}`:      true,
		`{"discountCooldownDays": 3650}`:    true,
		`{"discountCooldownDays": 0}`:       false,
		`{"discountCooldownDays": 1.5}`:     false,
		`{"discountCooldownDays": "60"}`:    false,
		`{"discountCooldownDays": 3651}`:    false,
		`{"minimumCompletedOrders": 2}`:     true,
		`{"minimumPeriodDays": 360}`:        true,
		`{"minimumPeriodDays": 0}`:          false,
		`{"minimumPeriodDays": 90.5}`:       false,
		`{"minimumPeriodDays": "year"}`:     false,
		`{"minimumPeriodDays": 3651}`:       false,
		`{"minimumCompletedOrders": "two"}`: false,
		`{"newCustomerOnly": "yes"}`:        false,
		`{"locales": ["ru"]}`:               true,
		`[1, 2]`:                            false,
	} {
		if err := ValidatePromotionEligibility([]byte(raw)); (err == nil) != valid {
			t.Errorf("%s: valid=%t, got %v", raw, valid, err)
		}
	}
}

func TestPromotionCoversPeriod(t *testing.T) {
	const day = 24 * 60 * 60
	for _, check := range []struct {
		raw     string
		seconds int64
		covers  bool
	}{
		{``, 30 * day, true},
		{`{}`, 7 * day, true},
		{`{"discountCooldownDays": 60}`, 30 * day, true},
		{`{"minimumPeriodDays": 360}`, 360 * day, true},
		{`{"minimumPeriodDays": 360}`, 365 * day, true},
		{`{"minimumPeriodDays": 360}`, 180 * day, false},
		{`{"minimumPeriodDays": 360}`, 30 * day, false},
		{`{"minimumPeriodDays": "year"}`, 360 * day, false},
		{`not json`, 360 * day, false},
	} {
		if got := PromotionCoversPeriod([]byte(check.raw), check.seconds); got != check.covers {
			t.Errorf("%s for %d days: covers=%t, want %t", check.raw, check.seconds/day, got, check.covers)
		}
	}
	if days := PromotionMinimumPeriodDays([]byte(`{"minimumPeriodDays": 180}`)); days != 180 {
		t.Errorf("minimum period = %d, want 180", days)
	}
	if days := PromotionMinimumPeriodDays([]byte(`{}`)); days != 0 {
		t.Errorf("no minimum period read as %d", days)
	}
}
