package accountcheckout

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"

	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/commercepg"
)

// WalletBalance is the customer's credit in one currency: what the ledger
// holds, what unpaid orders reserve, and what a new order may spend. It is
// commercepg.WalletBalance, read through the single implementation of that
// rule.
type WalletBalance = commercepg.WalletBalance

// WalletEntry is one customer-visible ledger movement.
type WalletEntry struct {
	ID          string
	Type        string
	AmountMinor int64
	Currency    string
	OccurredAt  time.Time
	// Source is what moved the balance — the ledger's reference type: a
	// top-up, an order, a promo code, a gift, an operator. The type alone says
	// only the direction, so a gift and a top-up were both "credit".
	Source string
	// OrderID is the order behind a movement made by one, so the row can lead
	// to it; empty for everything else.
	OrderID string
	// Reason is the operator's own note on an adjustment they made by hand. It
	// is shown because a balance that changed without explanation is worse
	// than one whose explanation was written for staff. Every other
	// transaction's reason is a line the code wrote for the ledger — "wallet
	// top-up paid", a reviewer's note on a reversed reward — and stays there.
	Reason string
}

// WalletView is the wallet screen: what the customer holds and what they may do
// about it.
type WalletView struct {
	Balances []WalletBalance
	// Currency is the settlement currency a top-up defaults to.
	Currency string
	// TopUpEnabled, MinimumMinor, MaximumMinor, and Presets come from the
	// operator's configured limits, so a panel never offers an amount the store
	// would refuse.
	TopUpEnabled bool
	MinimumMinor int64
	MaximumMinor int64
	Presets      []int64
	// RemainingWindowMinor is what the customer may still credit inside the
	// rolling window, which is the limit most top-up refusals are about.
	RemainingWindowMinor int64
	Providers            []PaymentChoice
	// PendingTopUps are the customer's top-up orders still waiting to be paid.
	// A top-up is not in the order history — it buys nothing — so without this
	// a top-up whose provider page was closed, or whose intent the provider
	// refused, was reachable from nowhere.
	PendingTopUps []OrderSummary
}

// TopUp is a started wallet funding attempt.
type TopUp struct {
	OrderID     string
	Currency    string
	AmountMinor int64
	State       string
	Payment     PaymentHandle
}

// WalletHistory lists the customer's own ledger entries, newest first.
func (store *Store) WalletHistory(
	ctx context.Context, customerID, currency string, cursor Cursor, limit int,
) ([]WalletEntry, error) {
	limit = boundLimit(limit)
	rows, err := store.pool.Query(ctx, `SELECT e.id::text, t.type, e.amount_minor, e.currency,
		e.created_at, t.reference_type,
		CASE WHEN t.reference_type IN ('order', 'order_credit') THEN t.reference_id ELSE '' END,
		CASE WHEN t.reference_type = 'operator_adjustment' THEN COALESCE(t.reason, '') ELSE '' END
		FROM ledger_entries e JOIN ledger_transactions t ON t.id = e.transaction_id
		WHERE e.account_type = 'customer_wallet' AND e.user_id = $1::uuid
		  AND ($2 = '' OR e.currency = $2)
		  AND ($4::timestamptz IS NULL
		       OR e.created_at < $4::timestamptz
		       OR (e.created_at = $4::timestamptz AND e.id < NULLIF($5, '')::uuid))
		ORDER BY e.created_at DESC, e.id DESC LIMIT $3`,
		customerID, currency, limit, optionalTime(cursor.At), cursor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]WalletEntry, 0, limit)
	for rows.Next() {
		var entry WalletEntry
		if err = rows.Scan(&entry.ID, &entry.Type, &entry.AmountMinor, &entry.Currency,
			&entry.OccurredAt, &entry.Source, &entry.OrderID, &entry.Reason); err != nil {
			return nil, err
		}
		entry.OccurredAt = entry.OccurredAt.UTC()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// Wallet reads the balances together with the top-up policy that governs them.
func (service *Service) Wallet(ctx context.Context, customerID string) (WalletView, error) {
	balances, err := service.orders.WalletBalances(ctx, customerID)
	if err != nil {
		return WalletView{}, err
	}
	limits := service.orders.TopUpLimits()
	credited, err := service.orders.TopUpAllowance(ctx, customerID, service.settings.Currency)
	if err != nil {
		return WalletView{}, err
	}
	// A customer who has never held credit still needs a row to render: a wallet
	// with no line at all reads as "unavailable" rather than as "empty", and the
	// two lead somewhere different.
	if !holdsCurrency(balances, service.settings.Currency) {
		balances = append(balances, WalletBalance{Currency: service.settings.Currency})
	}
	view := WalletView{
		Balances: balances, Currency: service.settings.Currency,
		TopUpEnabled: limits.Enabled, MinimumMinor: limits.Minimum(),
		MaximumMinor: limits.MaximumMinor,
		// The presets are filtered by the domain against what the customer has
		// already credited, so an amount that is offered is one that would be
		// accepted.
		Presets: limits.OfferedPresets(credited),
	}
	if view.Providers, err = service.forCustomer(
		ctx, customerID, service.externalChoices(service.settings.Currency),
	); err != nil {
		return WalletView{}, err
	}
	if view.Presets == nil {
		view.Presets = []int64{}
	}
	if view.PendingTopUps, err = service.store.PendingTopUps(ctx, customerID); err != nil {
		return WalletView{}, err
	}
	if limits.WindowLimitMinor > 0 {
		remaining := limits.WindowLimitMinor - credited
		if remaining < 0 {
			remaining = 0
		}
		view.RemainingWindowMinor = remaining
	}
	return view, nil
}

// StartTopUp creates the top-up order and its provider payment.
//
// The idempotency key comes from the caller's Idempotency-Key header, so a
// retried request credits one top-up rather than two. Limits, validation, and
// the ledger movement all stay in commercepg; nothing about how much a customer
// may credit is decided here.
//
// The order and the payment are two steps, and the second can fail after the
// first has happened. When it does, the order is returned *with* the error:
// it exists, it is the customer's, it holds a place in the rolling window, and
// a provider that refused an intent is a retryable state — the order screen
// offers every method that can settle it. A caller that drops the order on
// error, as the handler once did, leaves the customer with a top-up they
// cannot see and cannot retry.
func (service *Service) StartTopUp(
	ctx context.Context, customerID, currency string, amountMinor int64,
	provider, idempotencyKey string,
) (TopUp, error) {
	return service.StartTopUpWith(ctx, customerID, currency, amountMinor, PaymentSelection{Provider: provider}, idempotencyKey)
}

// StartTopUpWith is StartTopUp with the customer's full payment selection.
func (service *Service) StartTopUpWith(
	ctx context.Context, customerID, currency string, amountMinor int64,
	selection PaymentSelection, idempotencyKey string,
) (TopUp, error) {
	provider := selection.Provider
	if currency == "" {
		currency = service.settings.Currency
	}
	if err := service.ProviderSettles(provider, currency); err != nil {
		return TopUp{}, err
	}
	if err := service.MethodAllowed(ctx, customerID, provider, selection.Method, amountMinor); err != nil {
		return TopUp{}, err
	}
	if provider == ProviderTelegramStars {
		linked, err := service.store.HasTelegramIdentity(ctx, customerID)
		if err != nil {
			return TopUp{}, err
		}
		if !linked {
			return TopUp{}, ErrProviderUnavailable
		}
	}
	order, err := service.orders.CreateTopUpOrder(ctx, commercepg.TopUpInput{
		CustomerID: customerID, Currency: currency,
		AmountMinor: amountMinor, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return TopUp{}, err
	}
	result := TopUp{
		OrderID: UUIDText(order.ID), Currency: order.Currency,
		AmountMinor: order.SubtotalMinor, State: order.State,
	}
	handle, err := service.StartPayment(ctx, PaymentRequest{
		OrderID: result.OrderID, Provider: provider,
		Description: "Wallet top-up", Channel: "customer_web",
		SaveMethod: selection.SaveMethod, Method: selection.Method,
	})
	if err != nil {
		return result, err
	}
	handle.Handoff, handle.CheckoutURL = service.Handoff(ctx, handle.Provider, handle.CheckoutURL, result.OrderID)
	result.Payment = handle
	return result, nil
}

// PaymentGuidance is the operator's text and switches for paying outside a
// provider's checkout, in the customer's language.
type PaymentGuidance struct {
	ManualInstructions string
	SupportTopUp       bool
}

// PaymentGuidance reads what the operator tells customers about manual
// transfers and top-ups through support. A missing settings row is no
// guidance, not an error.
func (store *Store) PaymentGuidance(ctx context.Context, locale string) (PaymentGuidance, error) {
	var ru, en string
	var guidance PaymentGuidance
	err := store.pool.QueryRow(ctx, `SELECT manual_instructions_ru, manual_instructions_en, support_topup_enabled
		FROM commerce_settings WHERE singleton`).Scan(&ru, &en, &guidance.SupportTopUp)
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentGuidance{}, nil
	}
	if err != nil {
		return PaymentGuidance{}, err
	}
	guidance.ManualInstructions = en
	if strings.HasPrefix(locale, "ru") || en == "" {
		guidance.ManualInstructions = ru
		if guidance.ManualInstructions == "" {
			guidance.ManualInstructions = en
		}
	}
	return guidance, nil
}

// PendingTopUps lists the customer's top-up orders that are still waiting to
// be paid, newest first.
//
// A top-up order is the one with no order line: it buys nothing, it moves
// money in. That is exactly why the order history omits it, and exactly why
// the wallet has to list it instead.
func (store *Store) PendingTopUps(ctx context.Context, customerID string) ([]OrderSummary, error) {
	rows, err := store.pool.Query(ctx, `SELECT `+orderColumns+` `+orderJoins+`
		WHERE o.user_id = $1::uuid
		  AND ol.order_id IS NULL
		  AND o.state = 'pending'
		  AND o.expires_at > now()
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT 10`, customerID, "en")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	orders := make([]OrderSummary, 0, 4)
	for rows.Next() {
		summary, scanErr := scanOrder(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		orders = append(orders, summary)
	}
	return orders, rows.Err()
}

func holdsCurrency(balances []WalletBalance, currency string) bool {
	for _, balance := range balances {
		if balance.Currency == currency {
			return true
		}
	}
	return false
}

// externalChoices lists the methods that can settle an arbitrary amount in one
// currency. A top-up is not tied to a plan, so it has no price list to filter by.
func (service *Service) externalChoices(currency string) []PaymentChoice {
	choices := make([]PaymentChoice, 0, 4)
	for _, option := range service.payments.Options() {
		if !option.Enabled || !option.Supports(currency) {
			continue
		}
		choices = append(choices, ChoiceFrom(option, currency, 0))
	}
	return choices
}

// TopUpRejection recovers the stable machine reason from a wrapped top-up
// rejection so the panel can show localized copy for it.
func TopUpRejection(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	for _, reason := range []string{
		commerce.TopUpDisabled, commerce.TopUpBelowMinimum, commerce.TopUpAboveMaximum,
		commerce.TopUpWindowExceeded, commerce.TopUpInvalidAmount,
	} {
		if len(message) >= len(reason) && message[len(message)-len(reason):] == reason {
			return reason
		}
	}
	return ""
}
