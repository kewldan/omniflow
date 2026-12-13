//go:build integration

package integrationtest

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/omniflow/omniflow/internal/accountcheckout"
	"github.com/omniflow/omniflow/internal/fxrate"
	"github.com/omniflow/omniflow/internal/payments"
	"github.com/omniflow/omniflow/internal/paymentservice"
)

// invoicingStars is the Stars adapter with Telegram's answer to
// createInvoiceLink replaced, so the test sees what would have been invoiced.
type invoicingStars struct {
	*payments.TelegramStars
	sent []payments.StarsInvoice
	err  error
}

func (stars *invoicingStars) InvoiceLink(_ context.Context, invoice payments.StarsInvoice) (string, error) {
	stars.sent = append(stars.sent, invoice)
	return "https://t.me/$invoice", stars.err
}

// The invoice the Mini App opens is for the customer's own started Stars
// payment, at the order's fixed quote, and stops being available once paid.
func TestStarsInvoiceIsForTheOwnersUnpaidOrderAtItsQuote(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	actor := harness.operator(ctx, t, "stars-invoice@omniflow.test")
	rates := fxrate.New(harness.pool, fxrate.Options{})
	if _, err := rates.SaveSettings(ctx, fxrate.Settings{StarsEnabled: true, StarsCurrency: "RUB", StarsRateMode: "manual",
		StarsRateMinor: 180, StarsUSDMicros: 13000, USDRUBMode: "auto"}, actor); err != nil {
		t.Fatal(err)
	}
	store := harness.commerceStore(t, testOptions())
	stars := &invoicingStars{TelegramStars: (&payments.TelegramStars{}).WithConversion(rates.Convertible)}
	paymentService := paymentservice.New(harness.pool, store, stars)
	checkout, err := accountcheckout.New(harness.pool, store, paymentService, accountcheckout.Options{
		Logger: slog.New(slog.DiscardHandler), Settings: accountcheckout.Settings{Currency: "RUB", PublicURL: "https://example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	customer := harness.telegramCustomer(ctx, t, "71001")
	stranger := harness.telegramCustomer(ctx, t, "71002")
	topUp, err := checkout.StartTopUp(ctx, customer, "RUB", 18050, "telegram_stars", "stars-invoice-0001")
	if err != nil {
		t.Fatal(err)
	}

	link, err := checkout.StarsInvoice(ctx, customer, topUp.OrderID, "ru")
	if err != nil || link != "https://t.me/$invoice" {
		t.Fatalf("invoice = %q (%v)", link, err)
	}
	if len(stars.sent) != 1 || stars.sent[0].Payload != topUp.OrderID || stars.sent[0].Stars != 101 {
		t.Fatalf("invoiced = %+v, want the order at its quote of 101", stars.sent)
	}
	if sent := stars.sent[0]; sent.Title == "" || sent.Label == "" || sent.Description == "" {
		t.Fatalf("Telegram refuses an empty field: %+v", sent)
	}

	if _, err = checkout.StarsInvoice(ctx, stranger, topUp.OrderID, "ru"); err == nil {
		t.Fatal("somebody else's order was invoiced")
	}
	stars.err = payments.ErrProviderResponse
	if _, err = checkout.StarsInvoice(ctx, customer, topUp.OrderID, "ru"); !errors.Is(err, accountcheckout.ErrProviderUnavailable) {
		t.Fatalf("Telegram's refusal = %v", err)
	}
	stars.err = nil

	if _, err = paymentService.SettleTelegramStars(ctx, paymentservice.StarsSettlement{
		OrderID: topUp.OrderID, ChargeID: "charge-in-place", AmountMinor: 101, UpdateID: 1,
	}); err != nil {
		t.Fatal(err)
	}
	before := len(stars.sent)
	if _, err = checkout.StarsInvoice(ctx, customer, topUp.OrderID, "ru"); err == nil || len(stars.sent) != before {
		t.Fatalf("a paid order was invoiced again (%v)", err)
	}
	if balance := harness.walletBalance(ctx, t, customer); balance != 18050 {
		t.Fatalf("balance = %d, want the ruble amount", balance)
	}
}
