//go:build integration

package integrationtest

import (
	"context"
	"testing"

	"github.com/omniflow/omniflow/internal/accountcheckout"
)

// A wallet movement names what made it and, when an order did, that order.
// The only words it carries are an operator's own note on an adjustment made
// by hand: every other transaction's reason is a line the code wrote for the
// ledger — "wallet top-up paid", a reviewer's note on a reversed reward — and
// used to be printed to the customer under the row.
func TestWalletHistoryNamesItsSourceAndKeepsLedgerNotesToItself(t *testing.T) {
	harness := newHarness(t)
	ctx := context.Background()
	store := harness.commerceStore(t, testOptions())
	customerID := harness.customer(ctx, t)

	if err := store.AdjustWallet(ctx, customerID, "RUB", 2900, "credit", "carry", "history-carry",
		"Balance carried over from the previous bot", "operator-1"); err != nil {
		t.Fatalf("adjust wallet: %v", err)
	}
	const orderID = "0197c1de-0000-7000-8000-0000000000b1"
	post := func(kind, referenceType, referenceID, key, reason string, amount int64) {
		t.Helper()
		var transactionID string
		if err := harness.pool.QueryRow(ctx, `INSERT INTO ledger_transactions
			(type, reference_type, reference_id, idempotency_key, reason)
			VALUES ($1, $2, $3, $4, $5) RETURNING id::text`,
			kind, referenceType, referenceID, key, reason).Scan(&transactionID); err != nil {
			t.Fatalf("post %s: %v", referenceType, err)
		}
		if _, err := harness.pool.Exec(ctx, `INSERT INTO ledger_entries
			(transaction_id, account_type, user_id, currency, amount_minor) VALUES
			($1::uuid, 'customer_wallet', $2::uuid, 'RUB', $3),
			($1::uuid, 'platform_clearing', NULL, 'RUB', -$3)`,
			transactionID, customerID, amount); err != nil {
			t.Fatalf("post %s entries: %v", referenceType, err)
		}
	}
	post("credit", "wallet_topup", "topup-order", "history-topup", "wallet top-up paid", 50000)
	post("correction", "referral_reward", "reward-1", "history-reversal",
		"referral reward reversed: same device as two other accounts", -1000)
	post("payment", "order", orderID, "history-order", "", -22900)

	entries, err := accountcheckout.NewStore(harness.pool).WalletHistory(ctx, customerID, "RUB", accountcheckout.Cursor{}, 20)
	if err != nil {
		t.Fatalf("wallet history: %v", err)
	}
	type shown struct{ orderID, reason string }
	got := map[string]shown{}
	for _, entry := range entries {
		got[entry.Source] = shown{orderID: entry.OrderID, reason: entry.Reason}
	}
	want := map[string]shown{
		"operator_adjustment": {reason: "Balance carried over from the previous bot"},
		"wallet_topup":        {},
		"referral_reward":     {},
		"order":               {orderID: orderID},
	}
	if len(got) != len(want) {
		t.Fatalf("history = %+v, want one entry per source in %+v", entries, want)
	}
	for source, expected := range want {
		if got[source] != expected {
			t.Errorf("%s = %+v, want %+v", source, got[source], expected)
		}
	}
}
