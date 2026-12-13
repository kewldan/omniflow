package paymentservice

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/fxrate"
	"github.com/omniflow/omniflow/internal/payments"
)

// providerDisplayOrder keeps customer-facing provider lists stable regardless of
// map iteration order.
var providerDisplayOrder = map[string]int{"telegram_stars": 1, "yookassa": 2, "cryptobot": 3, "manual": 9}

// Enabled reports whether an adapter is configured for this installation.
func (service *Service) Enabled(provider string) bool {
	_, found := service.providers[provider]
	return found
}

// StarsSettlement is a successful Telegram Stars payment as reported by the
// authenticated Bot API update stream.
type StarsSettlement struct {
	// OrderID is the invoice payload the bot generated. It is the merchant
	// reference and is never taken from an untrusted source.
	OrderID string
	// ChargeID is telegram_payment_charge_id, the reference refunds need.
	ChargeID string
	// AmountMinor is the whole number of Stars charged.
	AmountMinor int64
	// UpdateID makes the stored raw event traceable to one Telegram update.
	UpdateID int64
}

// SettleTelegramStars applies a Stars payment received on the bot's own update
// stream. Telegram does not sign these updates for a public webhook route, so
// settlement never enters HandleWebhook; instead the charge identifier is the
// deduplication key, which makes a redelivered update a no-op.
func (service *Service) SettleTelegramStars(ctx context.Context, settlement StarsSettlement) (string, error) {
	provider, ok := service.providers["telegram_stars"]
	if !ok {
		return "", payments.ErrUnsupported
	}
	if settlement.ChargeID == "" || settlement.AmountMinor <= 0 {
		return "", errors.New("Telegram Stars settlement requires a charge identifier and a positive amount")
	}
	orderID, err := parseUUID(settlement.OrderID)
	if err != nil {
		return "", err
	}
	// The stored raw body is Omniflow's own minimal projection of the update:
	// enough to audit the settlement, with no message content or account data.
	raw, err := json.Marshal(map[string]any{"updateId": settlement.UpdateID, "orderId": settlement.OrderID, "chargeId": settlement.ChargeID, "amountMinor": settlement.AmountMinor, "currency": "XTR"})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	queries := dbgen.New(service.pool)
	stored, err := queries.InsertWebhookEvent(ctx, dbgen.InsertWebhookEventParams{Provider: provider.Name(), ProviderEventID: "charge:" + settlement.ChargeID, SignatureValid: true, BodySha256: digest[:], RawBody: raw, Headers: []byte(`{"source":"telegram_bot_api"}`)})
	if err != nil {
		return "", err
	}
	if stored.Status == "processed" || stored.Status == "ignored" {
		return "duplicate", nil
	}
	intent, err := queries.GetPaymentIntentByProviderReference(ctx, dbgen.GetPaymentIntentByProviderReferenceParams{Provider: provider.Name(), ProviderReference: optionalText(settlement.ChargeID)})
	if errors.Is(err, pgx.ErrNoRows) {
		intent, err = queries.GetPaymentIntentByOrderProvider(ctx, dbgen.GetPaymentIntentByOrderProviderParams{OrderID: orderID, Provider: provider.Name()})
	}
	if err != nil {
		_, _ = queries.CompleteWebhookEvent(ctx, dbgen.CompleteWebhookEventParams{WebhookEventID: stored.ID, Status: "failed", ErrorCode: optionalText("payment_not_found")})
		return "", err
	}
	if intent.OrderID != orderID {
		_, _ = queries.CompleteWebhookEvent(ctx, dbgen.CompleteWebhookEventParams{WebhookEventID: stored.ID, Status: "failed", ErrorCode: optionalText("order_mismatch")})
		return "", errors.New("Telegram Stars charge does not belong to the referenced order")
	}
	// Record the charge reference before settling so a retry can find the intent
	// again and so refundStarPayment has the identifier it requires.
	if !intent.ProviderReference.Valid {
		if intent, err = queries.UpdatePaymentIntentStatus(ctx, dbgen.UpdatePaymentIntentStatusParams{PaymentIntentID: intent.ID, Status: intent.Status, ProviderReference: optionalText(settlement.ChargeID)}); err != nil {
			return "", err
		}
	}
	order, err := queries.GetOrder(ctx, intent.OrderID)
	if err != nil {
		return "", err
	}
	late := order.ExpiresAt.Valid && service.clock().After(order.ExpiresAt.Time)
	received := commerce.Money{Amount: settlement.AmountMinor, Currency: intent.Currency}
	if intent.Currency != "XTR" {
		// A ruble order paid in Stars: the Stars charged are mapped back onto
		// the order's currency through the quote the invoice was sent at. The
		// exact quote settles the exact amount; any other count is converted
		// at the quote's rate, so an underpayment is classified as one.
		var quotedAmount, quotedStars, rate int64
		if quoteErr := service.pool.QueryRow(ctx, `SELECT amount_minor, stars, rate_minor FROM stars_quotes WHERE order_id = $1`,
			intent.OrderID).Scan(&quotedAmount, &quotedStars, &rate); quoteErr != nil {
			_, _ = queries.CompleteWebhookEvent(ctx, dbgen.CompleteWebhookEventParams{WebhookEventID: stored.ID, Status: "failed", ErrorCode: optionalText("stars_quote_missing")})
			return "", fmt.Errorf("Telegram Stars charge for a converted order has no quote: %w", quoteErr)
		}
		received.Amount = settlement.AmountMinor * rate
		if settlement.AmountMinor == quotedStars {
			received.Amount = quotedAmount
		}
	}
	_, classification, err := service.commerce.RecordProviderPayment(ctx, uuidString(intent.ID), "stars:"+settlement.ChargeID, received, late)
	status, errorCode := "processed", pgtype.Text{}
	if err != nil {
		status, errorCode = "failed", optionalText(classification)
	}
	if _, completeErr := queries.CompleteWebhookEvent(ctx, dbgen.CompleteWebhookEventParams{WebhookEventID: stored.ID, Status: status, ErrorCode: errorCode}); completeErr != nil && err == nil {
		return classification, completeErr
	}
	return classification, err
}

// StarsInvoiceLink creates a Telegram Stars invoice for one order at the
// order's fixed quote — the number the bot's own invoice, its pre-checkout
// probe, and settlement all read.
func (service *Service) StarsInvoiceLink(
	ctx context.Context, orderID, currency string, amountMinor int64, invoice payments.StarsInvoice,
) (string, error) {
	provider, ok := service.providers["telegram_stars"].(interface {
		InvoiceLink(context.Context, payments.StarsInvoice) (string, error)
	})
	if !ok {
		return "", payments.ErrUnsupported
	}
	invoice.Payload, invoice.Stars = orderID, amountMinor
	if currency != "XTR" {
		quote, err := fxrate.New(service.pool, fxrate.Options{}).QuoteOrder(ctx, orderID)
		if err != nil {
			return "", err
		}
		invoice.Stars = quote.Stars
	}
	return provider.InvoiceLink(ctx, invoice)
}

// NewStarsPayerResolver resolves the Telegram account that paid a Stars charge
// from the payment intent's non-secret receipt metadata. refundStarPayment
// needs it, and Omniflow never stores it anywhere else.
func NewStarsPayerResolver(pool *pgxpool.Pool) payments.StarsCustomerResolver {
	return func(ctx context.Context, chargeID string) (int64, error) {
		intent, err := dbgen.New(pool).GetPaymentIntentByProviderReference(ctx, dbgen.GetPaymentIntentByProviderReferenceParams{Provider: "telegram_stars", ProviderReference: optionalText(chargeID)})
		if err != nil {
			return 0, fmt.Errorf("resolve Telegram Stars payer: %w", err)
		}
		var metadata struct {
			TelegramUserID int64 `json:"telegramUserId"`
		}
		if err := json.Unmarshal(intent.ReceiptMetadata, &metadata); err != nil {
			return 0, fmt.Errorf("resolve Telegram Stars payer: %w", err)
		}
		return metadata.TelegramUserID, nil
	}
}
