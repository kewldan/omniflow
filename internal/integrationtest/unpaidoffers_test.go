//go:build integration

package integrationtest

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/omniflow/omniflow/internal/botapp"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/commercepg"
	"github.com/omniflow/omniflow/internal/retention"
)

// A personal offer is spent by a paid order. One that was only opened gives it
// back when it closes, and money that arrives late takes it again.
func TestAnUnpaidOrderGivesItsPersonalOfferBack(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	bot, err := botapp.NewPostgresStoreWithPool(harness.pool)
	if err != nil {
		t.Fatal(err)
	}
	plan := harness.catalog(ctx, t, "unpaid-offer", 22900)
	customer := harness.customer(ctx, t)
	if _, _, err = bot.IssueWinbackOffer(ctx, customer, "00000000-0000-0000-0000-000000000001",
		botapp.WinbackWave{Number: 1, AfterDays: 2, Percent: 10, ValidFor: 24 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	status := func() string {
		t.Helper()
		var value string
		if scanErr := harness.pool.QueryRow(ctx, `SELECT status FROM personal_offers WHERE user_id = $1::uuid`, customer).Scan(&value); scanErr != nil {
			t.Fatal(scanErr)
		}
		return value
	}
	open := func(key string) string {
		t.Helper()
		order, orderErr := store.CreateOrder(ctx, commercepg.CreateOrderInput{
			CustomerID: customer, PlanVersionID: plan, Currency: "RUB", Operation: "purchase", IdempotencyKey: key,
		})
		if orderErr != nil {
			t.Fatal(orderErr)
		}
		if order.DiscountMinor != 2290 || status() != "redeemed" {
			t.Fatalf("order %s: discount %d, offer %s", key, order.DiscountMinor, status())
		}
		return uuidText(order.ID)
	}

	first := open("unpaid-first")
	if _, err = store.CancelOrder(ctx, first, "unpaid-cancel", "test"); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "active" {
		t.Fatalf("offer after a cancelled order: %s, want active", got)
	}

	second := open("unpaid-second")
	if _, err = harness.pool.Exec(ctx, `UPDATE orders SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, second); err != nil {
		t.Fatal(err)
	}
	if err = store.MaintenancePass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "active" {
		t.Fatalf("offer after an expired order: %s, want active", got)
	}

	var intent string
	if err = harness.pool.QueryRow(ctx, `INSERT INTO payment_intents
		(order_id, provider, status, amount_minor, currency, idempotency_key)
		VALUES ($1::uuid, 'manual', 'pending', 20610, 'RUB', 'unpaid-late') RETURNING id::text`, second).Scan(&intent); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.RecordProviderPayment(ctx, intent, "unpaid-late-event", commerce.Money{Amount: 20610, Currency: "RUB"}, true); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "redeemed" {
		t.Fatalf("offer after the late payment: %s, want redeemed", got)
	}
}

// The limits saved in the panel are the ones orders are held to; the
// environment only seeds them.
func TestPanelLimitsGovernOrders(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	store := harness.commerceStore(t, testOptions())
	customer := harness.customer(ctx, t)
	if _, err := harness.pool.Exec(ctx, `INSERT INTO commerce_settings
		(topup_minimum_minor, topup_maximum_minor, multi_subscription_enabled) VALUES (5000, 6000, false)
		ON CONFLICT (singleton) DO UPDATE SET topup_minimum_minor = 5000, topup_maximum_minor = 6000, multi_subscription_enabled = false`); err != nil {
		t.Fatal(err)
	}
	for amount, accepted := range map[int64]bool{2000: false, 5500: true, 7000: false} {
		_, err := store.CreateTopUpOrder(ctx, commercepg.TopUpInput{
			CustomerID: customer, Currency: "RUB", AmountMinor: amount, IdempotencyKey: "limit-" + time.Duration(amount).String(),
		})
		if (err == nil) != accepted {
			t.Fatalf("top-up of %d: %v, want accepted=%v", amount, err, accepted)
		}
	}
	if store.SubscriptionPolicy().MultiEnabled || store.TopUpLimits().MinimumMinor != 5000 {
		t.Fatal("the surfaces must show the panel's limits")
	}
}

// Dead sessions leave with the retention sweep; live ones stay.
func TestRetentionRemovesDeadSessions(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	customer := harness.customer(ctx, t)
	for index, expired := range []string{"40 days", "1 day"} {
		if _, err := harness.pool.Exec(ctx, `INSERT INTO customer_magic_links (user_id, token_hash, expires_at, created_at)
			VALUES ($1::uuid, decode(repeat($2, 32), 'hex'), now() - $3::interval, now() - $3::interval - interval '1 hour')`,
			customer, []string{"0a", "0b"}[index], expired); err != nil {
			t.Fatal(err)
		}
	}
	result := retention.New(harness.pool, slog.New(slog.DiscardHandler), retention.Config{}).Sweep(ctx)
	if result.MagicLinks != 1 {
		t.Fatalf("magic links removed: %d, want only the one past retention", result.MagicLinks)
	}
}

// Wallet money was counted when it was topped up: an order paid from the
// wallet adds nothing to the dashboard's revenue.
func TestDashboardRevenueLeavesWalletMoneyOut(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	customer := harness.customer(ctx, t)
	for key, wallet := range map[string]int64{"revenue-provider": 0, "revenue-mixed": 400, "revenue-wallet": 1000} {
		if _, err := harness.pool.Exec(ctx, `INSERT INTO orders
			(user_id, state, operation, currency, subtotal_minor, discount_minor, wallet_minor, external_minor, paid_minor, idempotency_key, paid_at)
			VALUES ($1::uuid, 'paid', 'purchase', 'RUB', 1000, 0, $2::bigint, 1000 - $2::bigint, 1000, $3, now() - interval '1 hour')`, customer, wallet, key); err != nil {
			t.Fatal(err)
		}
	}
	dashboard, err := newOperations(t, harness).Dashboard(ctx, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(dashboard.Revenue) != 1 || dashboard.Revenue[0].PaidMinor != 1600 {
		t.Fatalf("revenue = %+v, want 1600 of provider money", dashboard.Revenue)
	}
}
