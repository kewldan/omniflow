//go:build integration

package integrationtest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/omniflow/omniflow/internal/botapp"
	"github.com/omniflow/omniflow/internal/commercepg"
	"github.com/omniflow/omniflow/internal/panelpg"
)

// "A year for less": a discount held to periods of at least 360 days lowers the
// year and leaves the month and the quarter at their price, whether the code is
// typed or arrives as a personal offer. A customer who also holds a win-back
// offer keeps it on the month, where the year offer does not fit.
func TestPromotionMinimumPeriod(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	panel := newOperations(t, harness)
	actor := harness.operator(ctx, t, "minimum-period@example.test")
	store := harness.commerceStore(t, testOptions())
	planID := harness.planID(ctx, t, harness.catalog(ctx, t, "minimum-period-plan", 0))
	version, err := panel.CreatePlanVersion(ctx, planID, panelpg.PlanVersionInput{
		BillingPeriod: "month", DurationSeconds: 30 * 86_400, SquadSelection: "automatic",
		UpgradePolicy: "extend", DowngradePolicy: "at_expiry", CancellationPolicy: "at_expiry",
		TrialEligibility: "new_customer", Prices: map[string]int64{"RUB": 22_900},
		PlanVersionOptions: panelpg.PlanVersionOptions{
			Periods: []panelpg.PlanPeriod{
				{Days: 90, Currency: "RUB", AmountMinor: 49_900, ForPurchase: true, ForRenewal: true},
				{Days: 360, Currency: "RUB", AmountMinor: 179_900, ForPurchase: true, ForRenewal: true},
			},
		},
	}, actor)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	if _, err = panel.CreatePromotion(ctx, panelpg.NewPromotion{
		Code: "too-long", Kind: "percent", Value: 1700, PerCustomer: 1, Active: true,
		Codes: []string{"TOOLONG"}, PlanIDs: []string{planID}, MinimumPeriodDays: 3651,
	}, actor); !errors.Is(err, panelpg.ErrValidaton) {
		t.Fatalf("a minimum period past ten years was accepted: %v", err)
	}
	year, err := panel.CreatePromotion(ctx, panelpg.NewPromotion{
		Code: "year-ahead", Kind: "percent", Value: 1700, PerCustomer: 1, Active: true,
		Codes: []string{"YEARAHEAD"}, PlanIDs: []string{planID}, MinimumPeriodDays: 360,
	}, actor)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	preview := func(customer, code string, days int) (commercepg.OrderQuote, error) {
		t.Helper()
		return store.PreviewOrder(ctx, commercepg.CreateOrderInput{
			CustomerID: customer, PlanVersionID: version.ID, Currency: "RUB", Operation: "purchase",
			PromoCode: code, PeriodDays: days, IdempotencyKey: "preview",
		})
	}

	// A typed code.
	typed := harness.customer(ctx, t)
	for _, days := range []int{0, 90} {
		if _, err = preview(typed, "YEARAHEAD", days); !errors.Is(err, commercepg.ErrPromoIneligible) {
			t.Fatalf("the year code on %d days: %v, want ineligible", days, err)
		}
	}
	quote, err := preview(typed, "YEARAHEAD", 360)
	if err != nil || quote.DiscountMinor != 30_583 {
		t.Fatalf("the year code on 360 days: discount %d (%v), want 17%% of 179900", quote.DiscountMinor, err)
	}

	// The same promotion as a personal offer, beside a win-back offer.
	offered := harness.customer(ctx, t)
	if _, err = harness.pool.Exec(ctx, `INSERT INTO personal_offers (user_id, promotion_id, title_ru, title_en, expires_at)
		VALUES ($1::uuid, $2::uuid, 'Год вперёд', 'A year ahead', now() + interval '7 days')`, offered, year.ID); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if quote, err = preview(offered, "", 0); err != nil || quote.DiscountMinor != 0 {
		t.Fatalf("the month with only the year offer: discount %d (%v), want the plain price", quote.DiscountMinor, err)
	}
	if quote, err = preview(offered, "", 360); err != nil || quote.DiscountMinor != 30_583 {
		t.Fatalf("the year with the year offer: discount %d (%v), want 30583", quote.DiscountMinor, err)
	}
	bot, err := botapp.NewPostgresStoreWithPool(harness.pool)
	if err != nil {
		t.Fatal(err)
	}
	wave := botapp.WinbackWave{Number: 2, AfterDays: 2, Percent: 10, ValidFor: 24 * time.Hour}
	if _, _, err = bot.IssueWinbackOffer(ctx, offered, "00000000-0000-0000-0000-000000000002", wave); err != nil {
		t.Fatalf("win-back: %v", err)
	}
	if quote, err = preview(offered, "", 0); err != nil || quote.DiscountMinor != 2_290 {
		t.Fatalf("the month with both offers: discount %d (%v), want the win-back's 10%% of 22900", quote.DiscountMinor, err)
	}
	if quote, err = preview(offered, "", 360); err != nil || quote.DiscountMinor != 30_583 {
		t.Fatalf("the year with both offers: discount %d (%v), want the year offer's 30583", quote.DiscountMinor, err)
	}
}
