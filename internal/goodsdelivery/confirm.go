package goodsdelivery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/goods"
)

// ConfirmationInterval is how often an accepted Fragment purchase is checked
// against the provider's history.
const ConfirmationInterval = time.Minute

// DefaultConfirmationTimeout is how long a confirmed payment may wait for its
// Stars to appear in history before an operator is asked to look.
const DefaultConfirmationTimeout = 24 * time.Hour

// ConfirmDue checks every due `confirming` delivery against its provider's
// history in one pass. It never submits a purchase, never retries one, and
// never refunds one: a payment that left the wallet stays owed until the
// transaction appears or a person resolves it.
func (worker *Worker) ConfirmDue(ctx context.Context) error {
	rows, err := dbgen.New(worker.pool).ListConfirmingGoodsDeliveries(ctx, 200)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	grouped := map[string][]dbgen.ListConfirmingGoodsDeliveriesRow{}
	for _, row := range rows {
		grouped[row.GoodsDelivery.ProviderSlug] = append(grouped[row.GoodsDelivery.ProviderSlug], row)
	}
	for slug, entries := range grouped {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := worker.confirmProvider(ctx, slug, entries); err != nil {
			worker.logger.Error("digital goods confirmation sweep failed",
				"provider", slug, "orders", len(entries), "error", err)
		}
	}
	return nil
}

func (worker *Worker) confirmProvider(
	ctx context.Context, slug string, rows []dbgen.ListConfirmingGoodsDeliveriesRow,
) error {
	provider, err := worker.providers.Provider(ctx, slug)
	if err != nil {
		return worker.deferOrParkConfirmations(ctx, rows, "provider_unavailable", 5*time.Minute)
	}
	confirmer, ok := provider.(goods.ConfirmationProvider)
	if !ok {
		return worker.deferOrParkConfirmations(ctx, rows, "history_unsupported", time.Hour)
	}
	requests := make([]goods.ConfirmationRequest, 0, len(rows))
	byID := make(map[string]dbgen.ListConfirmingGoodsDeliveriesRow, len(rows))
	for _, row := range rows {
		orderID := uuidString(row.GoodsDelivery.OrderID)
		accepted := confirmationAcceptedAt(row.GoodsDelivery)
		requests = append(requests, goods.ConfirmationRequest{
			OrderID: orderID, Recipient: row.RecipientUsername,
			Stars: int(row.StarQuantity), AcceptedAt: accepted,
		})
		byID[orderID] = row
	}
	results, err := confirmer.Confirm(ctx, requests)
	if err != nil {
		if deferErr := worker.deferOrParkConfirmations(ctx, rows, "history_unavailable", time.Minute); deferErr != nil {
			return deferErr
		}
		return err
	}
	timeout := worker.options.ConfirmationTimeout
	if timeout <= 0 {
		timeout = DefaultConfirmationTimeout
	}
	for _, result := range results {
		row, found := byID[result.OrderID]
		if !found {
			continue
		}
		if result.Confirmed {
			if err := worker.confirmOne(ctx, row, result); err != nil {
				worker.logger.Error("confirm digital goods delivery failed",
					"orderId", result.OrderID, "error", err)
			}
			continue
		}
		accepted := confirmationAcceptedAt(row.GoodsDelivery)
		if !accepted.IsZero() && worker.clock().Sub(accepted) >= timeout {
			if err := worker.parkUnconfirmed(ctx, row); err != nil {
				worker.logger.Error("park unconfirmed digital goods delivery failed",
					"orderId", result.OrderID, "error", err)
			}
			continue
		}
		if err := worker.deferConfirmation(ctx, row.GoodsDelivery.OrderID, "not_in_history", ConfirmationInterval); err != nil {
			worker.logger.Error("defer digital goods confirmation failed",
				"orderId", result.OrderID, "error", err)
		}
	}
	// Requests are matched by provider response; a provider that omitted an
	// order is treated as "not yet visible" rather than confirmed.
	seen := make(map[string]bool, len(results))
	for _, result := range results {
		seen[result.OrderID] = true
	}
	for _, row := range rows {
		if seen[uuidString(row.GoodsDelivery.OrderID)] {
			continue
		}
		if err := worker.deferConfirmation(ctx, row.GoodsDelivery.OrderID, "not_in_history", ConfirmationInterval); err != nil {
			worker.logger.Error("defer digital goods confirmation failed", "orderId", uuidString(row.GoodsDelivery.OrderID), "error", err)
		}
	}
	return nil
}

func confirmationAcceptedAt(delivery dbgen.GoodsDelivery) time.Time {
	if delivery.AcceptedAt.Valid {
		return delivery.AcceptedAt.Time.UTC()
	}
	if delivery.BroadcastingAt.Valid {
		return delivery.BroadcastingAt.Time.UTC()
	}
	return delivery.CreatedAt.Time.UTC()
}

func (worker *Worker) deferOrParkConfirmations(
	ctx context.Context, rows []dbgen.ListConfirmingGoodsDeliveriesRow, code string, delay time.Duration,
) error {
	timeout := worker.options.ConfirmationTimeout
	if timeout <= 0 {
		timeout = DefaultConfirmationTimeout
	}
	var firstErr error
	for _, row := range rows {
		accepted := confirmationAcceptedAt(row.GoodsDelivery)
		if !accepted.IsZero() && worker.clock().Sub(accepted) >= timeout {
			if err := worker.parkUnconfirmed(ctx, row); err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := worker.deferConfirmation(ctx, row.GoodsDelivery.OrderID, code, delay); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (worker *Worker) deferConfirmation(
	ctx context.Context, orderID pgtype.UUID, code string, delay time.Duration,
) error {
	_, err := dbgen.New(worker.pool).DeferGoodsDeliveryConfirmation(ctx, dbgen.DeferGoodsDeliveryConfirmationParams{
		OrderID: orderID, Delay: interval(delay), LastErrorCode: optionalText(code),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// confirmOne records one order whose transaction appeared in history.
func (worker *Worker) confirmOne(
	ctx context.Context, row dbgen.ListConfirmingGoodsDeliveriesRow, result goods.ConfirmationResult,
) error {
	tx, err := worker.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	current, err := queries.LockGoodsDelivery(ctx, row.GoodsDelivery.OrderID)
	if err != nil {
		return err
	}
	if current.Status != "confirming" {
		// An operator or another sweep resolved it first. Never overwrite a
		// terminal decision; a history confirmation after refund is an
		// incident for the operator to see.
		if current.Status == "delivered" {
			return tx.Commit(ctx)
		}
		if err := enqueueNotice(ctx, queries, "incident",
			"goods-late-confirmation:"+uuidString(current.OrderID), map[string]any{
				"orderId": uuidString(current.OrderID), "provider": current.ProviderSlug,
				"status": "confirmed_after_" + current.Status, "reason": "operator_resolved_first",
			}); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if _, err = queries.ConfirmGoodsDelivery(ctx, current.OrderID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.Commit(ctx)
		}
		return err
	}
	if _, err = queries.SetGoodsOrderStatus(ctx, dbgen.SetGoodsOrderStatusParams{
		OrderID: current.OrderID, Status: "delivered",
	}); err != nil {
		return err
	}
	if err = worker.enqueueConfirmationSale(ctx, queries, current, row, result); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (worker *Worker) enqueueConfirmationSale(
	ctx context.Context, queries *dbgen.Queries, delivery dbgen.GoodsDelivery,
	row dbgen.ListConfirmingGoodsDeliveriesRow, result goods.ConfirmationResult,
) error {
	order, err := queries.GetGoodsOrder(ctx, delivery.OrderID)
	if err != nil {
		return err
	}
	product, err := queries.GetGoodsProduct(ctx, order.ProductID)
	if err != nil {
		return err
	}
	paid := order.QuotedPriceMinor - order.DiscountMinor
	payload := map[string]any{
		"event": "goods_sale", "kind": product.Kind, "orderId": uuidString(order.OrderID),
		"customerId": uuidString(order.UserID), "provider": delivery.ProviderSlug,
		"recipient": order.RecipientUsername, "recipientIsSelf": order.RecipientIsSelf,
		"stars": int(row.StarQuantity), "amountMinor": paid, "currency": order.Currency,
		"source": order.Source, "attempt": delivery.AttemptCount,
	}
	if buyer, buyerErr := queries.GetRemnawaveMappingByCustomer(ctx, order.UserID); buyerErr == nil && buyer.TelegramID.Valid {
		payload["buyerTelegramId"] = buyer.TelegramID.Int64
	}
	if row.StarQuantity > 0 {
		payload["pricePerStarMinor"] = paid / int64(row.StarQuantity)
	}
	deliveredAt := worker.clock().UTC()
	if !result.ConfirmedAt.IsZero() {
		deliveredAt = result.ConfirmedAt.UTC()
	}
	if order.CreatedAt.Valid {
		payload["deliverySeconds"] = int64(max(deliveredAt.Sub(order.CreatedAt.Time), 0).Seconds())
	}
	payload["dryRun"] = delivery.DryRun
	if delivery.ProviderConfirmed.Valid {
		payload["providerConfirmed"] = delivery.ProviderConfirmed.Bool
	}
	if delivery.SettlementTxHash.Valid && delivery.SettlementTxHash.String != "" {
		payload["txHash"] = delivery.SettlementTxHash.String
	}
	if delivery.SettlementCostNano.Valid {
		payload["costNano"] = delivery.SettlementCostNano.Int64
	}
	if delivery.SettledCostMinor.Valid {
		payload["costMinor"] = delivery.SettledCostMinor.Int64
		payload["marginMinor"] = paid - delivery.SettledCostMinor.Int64
	}
	if delivery.SettledRateMinor.Valid {
		payload["rateMinor"] = delivery.SettledRateMinor.Int64
	}
	if delivery.SettledRateSource.Valid {
		payload["rateSource"] = delivery.SettledRateSource.String
	}
	if reporter, ok := mustProvider(worker, ctx, delivery, product).(interface{ WalletAddress() string }); ok {
		if address := reporter.WalletAddress(); address != "" {
			payload["walletAddress"] = address
		}
	}
	return enqueueNotice(ctx, queries, "purchase", "goods-sale:"+uuidString(order.OrderID), payload)
}

func mustProvider(worker *Worker, ctx context.Context, delivery dbgen.GoodsDelivery, product dbgen.GoodsProduct) goods.Provider {
	provider, err := worker.providers.Provider(ctx, delivery.ProviderSlug)
	if err != nil {
		return nil
	}
	return provider
}

func (worker *Worker) parkUnconfirmed(
	ctx context.Context, row dbgen.ListConfirmingGoodsDeliveriesRow,
) error {
	tx, err := worker.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	if _, err = queries.ParkUnconfirmedGoodsDelivery(ctx, dbgen.ParkUnconfirmedGoodsDeliveryParams{
		OrderID: row.GoodsDelivery.OrderID, LastErrorCode: optionalText("delivery_not_confirmed"),
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if _, err = queries.SetGoodsOrderStatus(ctx, dbgen.SetGoodsOrderStatusParams{
		OrderID: row.GoodsDelivery.OrderID, Status: "needs_review",
	}); err != nil {
		return err
	}
	if err = enqueueNotice(ctx, queries, "fulfillment_failure",
		"goods-review:"+uuidString(row.GoodsDelivery.OrderID), map[string]any{
			"orderId": uuidString(row.GoodsDelivery.OrderID), "provider": row.GoodsDelivery.ProviderSlug,
			"status": "needs_review", "reason": "delivery_not_confirmed",
			"stars": row.StarQuantity, "recipient": row.RecipientUsername,
		}); err != nil {
		return err
	}
	worker.logger.Warn("digital goods delivery not confirmed in history; parked for review",
		"orderId", uuidString(row.GoodsDelivery.OrderID), "provider", row.GoodsDelivery.ProviderSlug)
	return tx.Commit(ctx)
}

func enqueueNotice(
	ctx context.Context, queries *dbgen.Queries, kind, dedupe string, payload map[string]any,
) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = queries.EnqueueOperatorNotification(ctx, dbgen.EnqueueOperatorNotificationParams{
		Kind: kind, DedupeKey: dedupe, Payload: encoded,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}
