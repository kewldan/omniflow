package paymentservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/payments"
)

// A refund is written down before the provider is asked.
//
// The order used to be the other way round: the provider moved the money
// first and the `refunds` row was inserted afterwards, so a process that
// stopped between the two had returned money with no local record of it — no
// row, no ledger movement, no change of order state, and nothing that would
// ever notice. Now the row exists, `pending` and without a provider reference,
// before any request leaves; the provider's answer is written onto it; and a
// row still waiting on an answer is asked about again with the same
// idempotency key until one arrives.

// refundRevivalBatch bounds one revival pass.
const refundRevivalBatch = 50

// Refusals a caller tells apart. Every other error from Refund is a request
// that was wrong in itself.
var (
	// ErrRefundUnanswered means the refund is recorded and the provider may or
	// may not have carried it out: it is asked about again under the same key,
	// and a second refund must not be opened meanwhile.
	ErrRefundUnanswered = errors.New("the provider has not confirmed the refund")
	// ErrPartialRefund refuses part of a payment to a provider that can only
	// return the whole of it.
	ErrPartialRefund = errors.New("this provider can only refund the whole payment")
	// ErrNothingToRefund means no settled provider payment of the order has
	// that much left to return.
	ErrNothingToRefund = errors.New("no provider payment of this order has that much left to refund")
)

// RefundOrder returns money for an order, through the settled payment that
// still holds the requested amount.
func (service *Service) RefundOrder(ctx context.Context, orderID, idempotencyKey string, amount commerce.Money, reason string) (dbgen.Refund, error) {
	id, err := parseUUID(orderID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	queries := dbgen.New(service.pool)
	intents, err := queries.ListOrderPaymentIntents(ctx, id)
	if err != nil {
		return dbgen.Refund{}, err
	}
	// A repeat of a refund already recorded belongs to the payment it was
	// recorded on, whatever that payment has left.
	for _, intent := range intents {
		if _, err = queries.GetRefundByIdempotency(ctx, dbgen.GetRefundByIdempotencyParams{PaymentIntentID: intent.ID, IdempotencyKey: idempotencyKey}); err == nil {
			return service.Refund(ctx, uuidString(intent.ID), idempotencyKey, amount, reason, nil)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Refund{}, err
		}
	}
	for _, intent := range intents {
		if intent.Status != "succeeded" || intent.Currency != amount.Currency {
			continue
		}
		reserved, reservedErr := queries.GetReservedRefundAmount(ctx, intent.ID)
		if reservedErr != nil {
			return dbgen.Refund{}, reservedErr
		}
		if amount.Amount <= intent.AmountMinor-reserved {
			return service.Refund(ctx, uuidString(intent.ID), idempotencyKey, amount, reason, nil)
		}
	}
	return dbgen.Refund{}, ErrNothingToRefund
}

// Refund returns money for a settled payment intent.
func (service *Service) Refund(ctx context.Context, paymentIntentID, idempotencyKey string, amount commerce.Money, reason string, receiptMetadata map[string]any) (dbgen.Refund, error) {
	if !validIdempotencyKey(idempotencyKey) || len(reason) == 0 {
		return dbgen.Refund{}, errors.New("refund requires a valid idempotency key and reason")
	}
	id, err := parseUUID(paymentIntentID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	connection, err := service.pool.Acquire(ctx)
	if err != nil {
		return dbgen.Refund{}, err
	}
	defer connection.Release()
	queries := dbgen.New(connection)
	lockKey := "refund:" + paymentIntentID
	if err = queries.AcquirePaymentMutationLock(ctx, lockKey); err != nil {
		return dbgen.Refund{}, err
	}
	defer func() { _ = queries.ReleasePaymentMutationLock(context.WithoutCancel(ctx), lockKey) }()
	intent, err := queries.GetPaymentIntent(ctx, id)
	if err != nil {
		return dbgen.Refund{}, err
	}
	if intent.Status != "succeeded" || amount.Currency != intent.Currency || amount.Amount <= 0 || amount.Amount > intent.AmountMinor {
		return dbgen.Refund{}, errors.New("invalid refund")
	}
	provider, ok := service.providers[intent.Provider]
	if !ok || !provider.Capabilities().Refunds || !intent.ProviderReference.Valid {
		return dbgen.Refund{}, payments.ErrUnsupported
	}
	if !provider.Capabilities().PartialRefund && amount.Amount != intent.AmountMinor {
		return dbgen.Refund{}, ErrPartialRefund
	}
	if existing, existingErr := queries.GetRefundByIdempotency(ctx, dbgen.GetRefundByIdempotencyParams{PaymentIntentID: intent.ID, IdempotencyKey: idempotencyKey}); existingErr == nil {
		if existing.AmountMinor != amount.Amount || existing.Currency != amount.Currency {
			return dbgen.Refund{}, errors.New("idempotency key was already used with different refund parameters")
		}
		if unanswered(existing) {
			// The same request again, for a refund whose provider answer was
			// never recorded: ask the provider again under the same key.
			return service.askProvider(ctx, queries, provider, intent, existing, true)
		}
		if existing.Status == "succeeded" {
			if err = service.postRefund(ctx, existing); err != nil {
				return dbgen.Refund{}, err
			}
		}
		return existing, nil
	} else if !errors.Is(existingErr, pgx.ErrNoRows) {
		return dbgen.Refund{}, existingErr
	}
	reserved, err := queries.GetReservedRefundAmount(ctx, intent.ID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	if reserved+amount.Amount > intent.AmountMinor {
		return dbgen.Refund{}, errors.New("refund exceeds the remaining provider-paid amount")
	}
	receipt, _ := json.Marshal(receiptMetadata)
	// The durable record comes first. It also reserves the amount, so a second
	// refund opened while the provider is answering cannot over-refund.
	refund, err := queries.CreateRefund(ctx, dbgen.CreateRefundParams{PaymentIntentID: intent.ID, Status: "pending", AmountMinor: amount.Amount, Currency: amount.Currency, Reason: reason, IdempotencyKey: idempotencyKey, ReceiptMetadata: receipt})
	if err != nil {
		return dbgen.Refund{}, err
	}
	if refund.AmountMinor != amount.Amount || refund.Currency != amount.Currency {
		return dbgen.Refund{}, errors.New("idempotency key was already used with different refund parameters")
	}
	return service.askProvider(ctx, queries, provider, intent, refund, false)
}

// unanswered reports whether a refund was written down but the provider's
// answer never was.
func unanswered(refund dbgen.Refund) bool {
	return refund.Status == "pending" && !refund.ProviderReference.Valid
}

// askProvider sends the refund to the provider under its own idempotency key
// and records the answer. The caller holds the intent's refund lock.
//
// A definite refusal on the first request means nothing moved, and the refund
// is marked failed so its amount stops being reserved. Anything else — a
// timeout, an outage, or a refusal on a request that may be a repeat of one
// that already succeeded — leaves the refund waiting, to be asked about again;
// a revival that cannot get an answer tells an operator once.
func (service *Service) askProvider(ctx context.Context, queries *dbgen.Queries, provider payments.Provider, intent dbgen.PaymentIntent, refund dbgen.Refund, revival bool) (dbgen.Refund, error) {
	amount := commerce.Money{Amount: refund.AmountMinor, Currency: refund.Currency}
	remote, err := provider.Refund(ctx, payments.RefundRequest{PaymentReference: intent.ProviderReference.String, IdempotencyKey: refund.IdempotencyKey, Amount: amount, Reason: refund.Reason})
	if err != nil {
		if !revival && (payments.Refused(err) || errors.Is(err, commerce.ErrCurrencyMismatch)) {
			if _, recordErr := queries.RecordRefundOutcome(ctx, dbgen.RecordRefundOutcomeParams{RefundID: refund.ID, Status: "failed"}); recordErr != nil {
				return dbgen.Refund{}, errors.Join(err, recordErr)
			}
			return dbgen.Refund{}, err
		}
		if revival {
			service.notifyRefundUnanswered(ctx, queries, intent, refund)
		}
		return dbgen.Refund{}, fmt.Errorf("%w: %w", ErrRefundUnanswered, err)
	}
	recorded, err := queries.RecordRefundOutcome(ctx, dbgen.RecordRefundOutcomeParams{RefundID: refund.ID, Status: remote.Status, ProviderReference: optionalText(remote.ProviderReference)})
	if errors.Is(err, pgx.ErrNoRows) {
		// Another request recorded the answer first; read what it wrote.
		recorded, err = queries.GetRefundByIdempotency(ctx, dbgen.GetRefundByIdempotencyParams{PaymentIntentID: intent.ID, IdempotencyKey: refund.IdempotencyKey})
	}
	if err != nil {
		return dbgen.Refund{}, err
	}
	if recorded.Status == "succeeded" {
		if err = service.postRefund(ctx, recorded); err != nil {
			return dbgen.Refund{}, err
		}
	}
	return recorded, nil
}

// postRefund moves the ledger for a succeeded refund and takes back what the
// money bought. It is idempotent: the ledger key is derived from the refund, so
// every path that finds the same refund posts it once.
func (service *Service) postRefund(ctx context.Context, refund dbgen.Refund) error {
	intentID := uuidString(refund.PaymentIntentID)
	key := "refund:" + refund.IdempotencyKey
	if strings.HasPrefix(refund.IdempotencyKey, reasonProviderRefund+":") || strings.HasPrefix(refund.IdempotencyKey, reasonProviderChargeback+":") {
		// A provider-reported refund's key names only the level reached, so
		// the ledger key adds the payment.
		key = "refund:" + intentID + ":" + refund.IdempotencyKey
	}
	_, err := service.commerce.RecordRefund(ctx, intentID, uuidString(refund.ID), key, commerce.Money{Amount: refund.AmountMinor, Currency: refund.Currency})
	return err
}

// notifyRefundUnanswered tells an operator that a refund's outcome at the
// provider is unknown and has to be checked there. It carries identifiers and
// the amount class only, and is deduplicated per refund.
func (service *Service) notifyRefundUnanswered(ctx context.Context, queries *dbgen.Queries, intent dbgen.PaymentIntent, refund dbgen.Refund) {
	payload, err := json.Marshal(map[string]any{
		"orderId": uuidString(intent.OrderID), "refundId": uuidString(refund.ID), "provider": intent.Provider,
		"currency": refund.Currency, "amountMinor": refund.AmountMinor, "status": "refund_outcome_unknown",
	})
	if err != nil {
		return
	}
	_, _ = queries.EnqueueOperatorNotification(ctx, dbgen.EnqueueOperatorNotificationParams{
		Kind: "incident", DedupeKey: "refund:" + uuidString(refund.ID) + ":unanswered", Payload: payload,
	})
}

// reviveRefunds finishes the refunds that stopped half way. It asks the
// provider again about every refund whose answer was never recorded, asks
// whether the ones it accepted have completed, and posts the succeeded ones
// that never reached the ledger. It runs in the reconciler loop, and reports
// only a refund it could not post: that one is money returned with the
// purchase still standing.
func (service *Service) reviveRefunds(ctx context.Context) error {
	queries := dbgen.New(service.pool)
	unanswered, err := queries.ListUnansweredRefunds(ctx, refundRevivalBatch)
	if err != nil {
		return err
	}
	for _, row := range unanswered {
		_, _ = service.ReviveRefund(ctx, uuidString(row.ID))
	}
	pollable := []string{}
	for name, provider := range service.providers {
		if _, ok := provider.(payments.RefundPoller); ok {
			pollable = append(pollable, name)
		}
	}
	unconfirmed, err := queries.ListUnconfirmedRefunds(ctx, dbgen.ListUnconfirmedRefundsParams{Providers: pollable, PageSize: refundRevivalBatch})
	if err != nil {
		return err
	}
	for _, row := range unconfirmed {
		_, _ = service.ConfirmRefund(ctx, uuidString(row.ID))
	}
	unposted, err := queries.ListUnpostedRefunds(ctx, refundRevivalBatch)
	if err != nil {
		return err
	}
	var failed error
	for _, row := range unposted {
		if postErr := service.postRefund(ctx, row); postErr != nil {
			failed = errors.Join(failed, fmt.Errorf("post refund %s: %w", uuidString(row.ID), postErr))
		}
	}
	return failed
}

// ConfirmRefund asks the provider whether a refund it accepted has completed,
// and records the outcome.
func (service *Service) ConfirmRefund(ctx context.Context, refundID string) (dbgen.Refund, error) {
	refund, queries, release, err := service.lockRefund(ctx, refundID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	defer release()
	if refund.Status != "pending" || !refund.ProviderReference.Valid {
		return refund, nil
	}
	intent, err := queries.GetPaymentIntent(ctx, refund.PaymentIntentID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	poller, ok := service.providers[intent.Provider].(payments.RefundPoller)
	if !ok {
		return dbgen.Refund{}, payments.ErrUnsupported
	}
	status := "pending"
	remote, pollErr := poller.PollRefund(ctx, refund.ProviderReference.String)
	if pollErr == nil {
		status = remote.Status
	}
	// Recorded even when nothing changed, so the next question waits its turn.
	recorded, err := queries.SettlePendingRefund(ctx, dbgen.SettlePendingRefundParams{RefundID: refund.ID, Status: status})
	if err = errors.Join(pollErr, err); err != nil {
		return dbgen.Refund{}, err
	}
	if recorded.Status == "succeeded" {
		if err = service.postRefund(ctx, recorded); err != nil {
			return dbgen.Refund{}, err
		}
	}
	return recorded, nil
}

// lockRefund reads a refund under its payment's refund lock. The caller
// releases it.
func (service *Service) lockRefund(ctx context.Context, refundID string) (dbgen.Refund, *dbgen.Queries, func(), error) {
	id, err := parseUUID(refundID)
	if err != nil {
		return dbgen.Refund{}, nil, nil, err
	}
	connection, err := service.pool.Acquire(ctx)
	if err != nil {
		return dbgen.Refund{}, nil, nil, err
	}
	queries := dbgen.New(connection)
	refund, err := queries.GetRefund(ctx, id)
	if err != nil {
		connection.Release()
		return dbgen.Refund{}, nil, nil, err
	}
	lockKey := "refund:" + uuidString(refund.PaymentIntentID)
	if err = queries.AcquirePaymentMutationLock(ctx, lockKey); err != nil {
		connection.Release()
		return dbgen.Refund{}, nil, nil, err
	}
	release := func() {
		_ = queries.ReleasePaymentMutationLock(context.WithoutCancel(ctx), lockKey)
		connection.Release()
	}
	// Read again under the lock: a request may have answered it meanwhile.
	if refund, err = queries.GetRefund(ctx, id); err != nil {
		release()
		return dbgen.Refund{}, nil, nil, err
	}
	return refund, queries, release, nil
}

// ReviveRefund resolves one refund recorded before its provider answered.
func (service *Service) ReviveRefund(ctx context.Context, refundID string) (dbgen.Refund, error) {
	refund, queries, release, err := service.lockRefund(ctx, refundID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	defer release()
	if !unanswered(refund) {
		return refund, nil
	}
	intent, err := queries.GetPaymentIntent(ctx, refund.PaymentIntentID)
	if err != nil {
		return dbgen.Refund{}, err
	}
	provider, ok := service.providers[intent.Provider]
	if !ok || !intent.ProviderReference.Valid {
		service.notifyRefundUnanswered(ctx, queries, intent, refund)
		return dbgen.Refund{}, payments.ErrUnsupported
	}
	return service.askProvider(ctx, queries, provider, intent, refund, true)
}
