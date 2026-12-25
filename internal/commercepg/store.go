package commercepg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/commerce"
	databaseutil "github.com/omniflow/omniflow/internal/database"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/loyalty"
)

// EnqueueFulfillment inserts the durable job that provisions one fulfillment
// operation, inside the transaction that created the operation. It is
// required: a settlement that commits without its job is a customer who paid
// and is never provisioned, which is exactly what a nil hook used to produce.
type EnqueueFulfillment func(context.Context, pgx.Tx, string) error

// Options are the operator-configured policies the store enforces. They are
// supplied by each process from configuration, so the API, the bot, and the
// worker all apply the same limits.
type Options struct {
	Subscriptions commerce.SubscriptionPolicy
	TopUp         commerce.TopUpLimits
	Logger        *slog.Logger
}

type Store struct {
	pool    *pgxpool.Pool
	enqueue EnqueueFulfillment
	clock   func() time.Time
	options Options
	// squads checks an order's squads against Remnawave before charging;
	// nil skips the check.
	squads *squadCheck
	// shown is the limits as last read for display; see policy.go.
	shown policyCache
}

// New builds the store. The pool and the fulfillment hook are required; see
// EnqueueFulfillment for why the hook may not be left out.
func New(pool *pgxpool.Pool, enqueue EnqueueFulfillment, options Options) (*Store, error) {
	if pool == nil {
		return nil, errors.New("commercepg: a database pool is required")
	}
	if enqueue == nil {
		return nil, errors.New("commercepg: a fulfillment enqueue hook is required")
	}
	store := &Store{pool: pool, enqueue: enqueue, clock: time.Now, options: options}
	if store.options.Logger == nil {
		store.options.Logger = slog.Default()
	}
	return store, nil
}

// MaintenancePass runs one commerce maintenance pass: expire orders whose
// payment window elapsed, expire wallet credits, and sweep saved carts.
//
// The worker runs it as a cluster-wide periodic job (see internal/jobs), so it
// happens once per interval however many processes are up. It used to be a
// ticker in every api replica, each one debiting wallets for the same carts.
func (store *Store) MaintenancePass(ctx context.Context) error {
	store.expirePendingOrders(ctx)
	if _, err := ReleaseUnpaidOffers(ctx, store.pool, ""); err != nil {
		store.options.Logger.Warn("personal offers of unpaid orders were not released", "error", err)
	}
	store.expireWalletCredits(ctx)
	// A saved cart is charged as soon as any wallet credit covers it, not
	// only when a top-up settles, so a referral reward or an operator
	// correction releases it too.
	store.SweepCarts(ctx, store.options.Logger)
	if _, err := store.ExpireTrafficPacks(ctx); err != nil {
		store.options.Logger.Warn("traffic pack expiry pass failed", "error", err)
	}
	return ctx.Err()
}

// expirePendingOrders closes orders whose payment window elapsed and removes
// the subscriptions those orders had opened and nothing else ever used.
func (store *Store) expirePendingOrders(ctx context.Context) {
	expired, err := dbgen.New(store.pool).ExpirePendingOrders(ctx)
	if err != nil {
		return
	}
	customers := make(map[pgtype.UUID]struct{}, len(expired))
	for _, order := range expired {
		if order.SubscriptionID.Valid {
			customers[order.UserID] = struct{}{}
		}
	}
	for userID := range customers {
		if _, err := store.ReleaseGhostSubscriptions(ctx, uuidString(userID)); err != nil {
			store.options.Logger.Warn("ghost subscription cleanup after expiry failed", "error", err)
		}
	}
}

// CancelOrder closes an order that has not been paid, records the mutation
// under the caller's idempotency key, and removes any subscription the order
// had opened that nothing else uses. A repeated call with the same key is a
// no-op. It is the cancel path for an operator; a customer surface with its
// own cancel statement calls ReleaseGhostSubscriptions after it commits.
func (store *Store) CancelOrder(ctx context.Context, orderID, idempotencyKey, reason string) (dbgen.Order, error) {
	id, err := parseUUID(orderID)
	if err != nil {
		return dbgen.Order{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return dbgen.Order{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	order, err := queries.CancelOrder(ctx, dbgen.CancelOrderParams{OrderID: id, IdempotencyKey: idempotencyKey, Reason: optionalText(reason)})
	if err != nil {
		return dbgen.Order{}, err
	}
	if order.SubscriptionID.Valid {
		if _, err = store.releaseGhostSubscriptions(ctx, queries, order.UserID); err != nil {
			return dbgen.Order{}, err
		}
	}
	if _, err = ReleaseUnpaidOffers(ctx, tx, uuidString(order.UserID)); err != nil {
		return dbgen.Order{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return dbgen.Order{}, err
	}
	return order, nil
}

// ReleaseGhostSubscriptions removes a customer's subscriptions that exist only
// because an order once opened them and that order then closed unpaid. It is
// safe to call after any cancellation or expiry, and a customer with nothing
// to release is a no-op. The number of rows removed is returned.
func (store *Store) ReleaseGhostSubscriptions(ctx context.Context, customerID string) (int, error) {
	userID, err := parseUUID(customerID)
	if err != nil {
		return 0, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	released, err := store.releaseGhostSubscriptions(ctx, dbgen.New(tx), userID)
	if err != nil {
		return 0, err
	}
	return released, tx.Commit(ctx)
}

// releaseGhostSubscriptions is the transactional core. The customer's
// subscriptions are locked the same way a purchase locks them, so a checkout
// resolving its target and this cleanup cannot interleave.
func (store *Store) releaseGhostSubscriptions(ctx context.Context, queries *dbgen.Queries, userID pgtype.UUID) (int, error) {
	if err := queries.LockCustomerSubscriptions(ctx, uuidString(userID)); err != nil {
		return 0, err
	}
	removed, err := queries.DeleteGhostSubscriptions(ctx, userID)
	if err != nil {
		return 0, err
	}
	return len(removed), nil
}

func (store *Store) expireWalletCredits(ctx context.Context) {
	entries, err := dbgen.New(store.pool).ListExpiredWalletCredits(ctx, 500)
	if err != nil {
		return
	}
	for _, entry := range entries {
		tx, beginErr := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if beginErr != nil {
			return
		}
		queries := dbgen.New(tx)
		key := "expiration:" + uuidString(entry.ID)
		if _, existingErr := queries.GetLedgerTransactionByIdempotency(ctx, key); existingErr == nil {
			_ = tx.Commit(ctx)
			continue
		} else if !errors.Is(existingErr, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			continue
		}
		transaction, createErr := queries.CreateLedgerTransaction(ctx, dbgen.CreateLedgerTransactionParams{Type: "expiration", ReferenceType: "ledger_entry", ReferenceID: uuidString(entry.ID), IdempotencyKey: key})
		if createErr == nil && entry.AmountToExpire > 0 {
			_, createErr = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "customer_wallet", UserID: entry.UserID, Currency: entry.Currency, AmountMinor: -entry.AmountToExpire})
		}
		if createErr == nil && entry.AmountToExpire > 0 {
			_, createErr = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "platform_clearing", Currency: entry.Currency, AmountMinor: entry.AmountToExpire})
		}
		if createErr != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		_ = tx.Commit(ctx)
	}
}

type CreateOrderInput struct {
	CustomerID     string
	PlanVersionID  string
	Currency       string
	Operation      string
	PromoCode      string
	IdempotencyKey string
	// ExpiresAt is when the payment window closes. Zero lets the store choose
	// from Provider.
	ExpiresAt time.Time
	// Provider is the payment provider the customer already chose, when the
	// surface knows it at order time. It only sets the payment window: a
	// manual transfer is given days rather than an hour. A surface that picks
	// the provider later leaves it empty, and the window is extended when the
	// intent is created.
	Provider string
	// SkipWallet keeps the customer's wallet balance out of this order. The
	// zero value applies the wallet first, which is the documented default.
	SkipWallet bool
	// SubscriptionID names the subscription this order changes. It is required
	// once an installation enables concurrent subscriptions and the customer
	// holds more than one; leaving it empty targets the primary subscription.
	SubscriptionID string
	// NewSubscription opens an additional subscription instead of changing an
	// existing one. It is only meaningful for a purchase.
	NewSubscription bool
	// SubscriptionLabel is the customer-visible name for a newly opened
	// subscription. An empty label falls back to a neutral default.
	SubscriptionLabel string
	// SelectedSquadIDs are the squads the customer chose from the plan's
	// selectable set. They are validated against the plan's squad policy.
	SelectedSquadIDs []string
	// autoOffer marks a quote priced with the customer's personal offer
	// rather than a code they entered.
	autoOffer bool
	// Addons are bought together with the plan and charged on the same order,
	// so one confirmation is one payment. They cover the full first period, so
	// no proration applies to them here.
	Addons []AddonSelection
	// PeriodDays chooses a billing period other than the version's own: one of
	// its listed periods, or a custom number of days. Zero is the version's
	// own duration and price.
	PeriodDays int
	// TrafficGB chooses a traffic volume in gigabytes other than the version's
	// own allowance, priced per gigabyte. Zero is the version's own.
	TrafficGB int
	// WalletOnly refuses the order with ErrWalletShort, creating nothing,
	// when the wallet does not cover all of it. A daily charge uses it so a
	// day is either paid or not ordered at all, never left pending.
	WalletOnly bool
}

// Promotion and policy rejections carry a stable machine reason so a customer
// surface can explain exactly why a code was refused.
var (
	ErrPromoUnknown    = errors.New("promo_unknown")
	ErrPromoIneligible = errors.New("promo_ineligible")
	ErrPromoExhausted  = errors.New("promo_exhausted")
	ErrPromoInvalid    = errors.New("promo_invalid")
	// ErrPromoDailyLimit reports a customer who already used as many distinct
	// codes in the last day as the operator allows.
	ErrPromoDailyLimit = errors.New("promo_daily_limit")
	// ErrPromoBelowCost reports a shop discount that would take the price under
	// what the provider charges. It is its own reason rather than folded into
	// ineligible, because the customer's next move differs: an ineligible code
	// is the wrong code, and this one is the right code on the wrong product.
	ErrPromoBelowCost = errors.New("promo_below_cost")
	// ErrCartMissing reports an operation on a saved cart the customer does not
	// have. It is separate from a rejection: there is nothing to reject.
	ErrCartMissing         = errors.New("cart_missing")
	ErrOperationForbidden  = errors.New("operation_forbidden")
	ErrPlanUnavailable     = errors.New("plan_unavailable")
	ErrTrialAlreadyClaimed = errors.New("trial_already_used")
	// ErrMaintenance refuses a new purchase while the installation is in
	// maintenance. Money already taken is untouched: only new orders stop.
	ErrMaintenance = errors.New("maintenance_active")
	// ErrSubscriptionUnknown is returned when a checkout names a subscription
	// that does not belong to the customer.
	ErrSubscriptionUnknown = errors.New("subscription_unknown")
	// ErrAddonUnavailable is returned when an add-on is archived, unpriced, or
	// not offered for the plan being changed.
	ErrAddonUnavailable = errors.New("addon_unavailable")
	// ErrAddonNotApplicable is an add-on that would grant nothing on its
	// target: traffic on an unlimited allowance, or slots on an unlimited
	// device count. It is refused before any money moves, and it is an
	// ErrAddonUnavailable to every caller that only knows that reason.
	ErrAddonNotApplicable = fmt.Errorf("%w: addon_not_applicable", ErrAddonUnavailable)
	// ErrNoActiveSubscription is returned when an add-on has nothing to attach
	// to, because the target subscription has no live entitlement.
	ErrNoActiveSubscription = errors.New("no_active_subscription")
)

// OrderQuote is the priced, validated result of evaluating a checkout intent
// against the catalog, promotions, and the customer's wallet. CreateOrder and
// PreviewOrder share it so a confirmed quote and the persisted order agree.
type OrderQuote struct {
	Plan          dbgen.GetPlanVersionForOrderRow
	DiscountMinor int64
	WalletBalance int64
	WalletMinor   int64
	ExternalMinor int64
	// SquadIDs is the resolved squad set: the plan's always-assigned squads
	// plus the customer's accepted selection.
	SquadIDs []string
	// AddonMinor is what the selected add-ons add to the order total.
	AddonMinor int64
	// LoyaltyDiscountMinor is the part of DiscountMinor the customer's loyalty
	// tier gave, and LoyaltyTier the tier's code. A promotion discounts what is
	// left after the tier's discount, so the two never add up to more than the
	// price.
	LoyaltyDiscountMinor int64
	LoyaltyTier          string
	// PromoDiscountMinor is the part of DiscountMinor the promo code gave.
	PromoDiscountMinor int64
	// CreditMinor is the unused remainder of the current period a prorated
	// plan change hands back, CreditRemainingSeconds the time it had left.
	// CreditAppliedMinor is the part of it this order spends, and
	// CreditToWalletMinor what stays in the wallet because the new price is
	// lower. WalletMinor includes the applied credit, since the credit lands
	// in the wallet when the order settles; WalletFundsMinor is the part of
	// WalletMinor that is the customer's own balance.
	CreditMinor            int64
	CreditRemainingSeconds int64
	CreditAppliedMinor     int64
	CreditToWalletMinor    int64
	WalletFundsMinor       int64
	addons                 []pricedAddon
	promo                  *dbgen.GetPromoForRedemptionRow
	credit                 *pendingCredit
}

// TotalMinor is what the customer owes before the wallet is applied.
func (quote OrderQuote) TotalMinor() int64 {
	return quote.Plan.AmountMinor - quote.DiscountMinor + quote.AddonMinor
}

// PreviewOrder prices a checkout intent without creating an order. It takes the
// same locks as CreateOrder and releases them by rolling back, so a preview can
// never redeem a promotion or reserve wallet credit.
func (store *Store) PreviewOrder(ctx context.Context, input CreateOrderInput) (OrderQuote, error) {
	userID, err := parseUUID(input.CustomerID)
	if err != nil {
		return OrderQuote{}, fmt.Errorf("customer ID: %w", err)
	}
	planVersionID, err := parseUUID(input.PlanVersionID)
	if err != nil {
		return OrderQuote{}, fmt.Errorf("plan version ID: %w", err)
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return OrderQuote{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return store.quote(ctx, dbgen.New(tx), userID, planVersionID, input)
}

// quote prices an order. With no promo code entered, the customer's best
// active personal offer (a win-back discount, an operator's offer) is applied
// by itself, the way Bedolaga applies its expiry-wave discounts; an offer that
// does not fit this order falls back to the plain price instead of failing.
func (store *Store) quote(ctx context.Context, queries *dbgen.Queries, userID, planVersionID pgtype.UUID, input CreateOrderInput) (OrderQuote, error) {
	if input.PromoCode == "" && commerce.SubscriptionOperation(input.Operation) {
		// Offers are tried best first, and one that does not fit this order —
		// another plan, a period shorter than it asks for — gives way to the
		// next rather than to the plain price.
		offerCodes, err := queries.ListPersonalOfferCodes(ctx, userID)
		if err == nil {
			for _, offerCode := range offerCodes {
				withOffer := input
				withOffer.PromoCode = offerCode
				// An offer the operator issued is not a code the customer chose,
				// so it does not count against the daily code limit.
				withOffer.autoOffer = true
				if quote, quoteErr := store.quoteWith(ctx, queries, userID, planVersionID, withOffer); quoteErr == nil {
					return quote, nil
				}
			}
		}
	}
	return store.quoteWith(ctx, queries, userID, planVersionID, input)
}

func (store *Store) quoteWith(ctx context.Context, queries *dbgen.Queries, userID, planVersionID pgtype.UUID, input CreateOrderInput) (OrderQuote, error) {
	plan, err := queries.GetPlanVersionForOrder(ctx, dbgen.GetPlanVersionForOrderParams{PlanVersionID: planVersionID, Currency: input.Currency})
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderQuote{}, ErrPlanUnavailable
	}
	if err != nil {
		return OrderQuote{}, err
	}
	// A chosen period other than the version's own replaces its price and its
	// duration for this order; the order records the period it bought.
	ownSeconds := plan.DurationSeconds
	if input.PeriodDays > 0 {
		if plan.AmountMinor, plan.DurationSeconds, err = store.periodPrice(ctx, queries, plan, input); err != nil {
			return OrderQuote{}, err
		}
	}
	// A chosen traffic volume adds its price to the period's and replaces the
	// version's allowance; the order records the volume it bought.
	if err = applyTrafficChoice(ctx, queries, &plan, input.TrafficGB, ownSeconds); err != nil {
		return OrderQuote{}, err
	}
	// The installation's switches sit above the version's own policies: an
	// upgrade or downgrade turned off everywhere reads as forbidden here, so
	// the rule below and assertOperationFits refuse it like any other.
	changePolicy, err := store.changePolicy(ctx, queries)
	if err != nil {
		return OrderQuote{}, err
	}
	plan.UpgradePolicy, plan.DowngradePolicy = changePolicy.Constrain(plan.UpgradePolicy, plan.DowngradePolicy)
	if !commerce.AllowedOperation(input.Operation, plan.UpgradePolicy, plan.DowngradePolicy) {
		return OrderQuote{}, ErrOperationForbidden
	}
	wallet, err := availableWallet(ctx, queries, userID, plan.Currency)
	if err != nil {
		return OrderQuote{}, err
	}
	// The loyalty tier is taken off the plan price first; a promo code then
	// discounts what remains, the way Bedolaga applies a promo group's discount
	// before a promo offer.
	var (
		loyaltyMinor int64
		loyaltyCode  string
		tier         loyalty.Tier
		held         bool
	)
	if commerce.SubscriptionOperation(input.Operation) {
		tier, held, err = store.customerLoyaltyTier(ctx, queries, userID)
		if err != nil {
			return OrderQuote{}, err
		}
		if held {
			// A group that restricts plans keeps its members to them.
			if !tier.AllowsPlan(uuidString(plan.PlanID)) {
				return OrderQuote{}, ErrPlanUnavailable
			}
			loyaltyMinor = loyalty.DiscountAt(plan.AmountMinor, tier.PlanDiscountBPS(plan.BillingPeriod))
		}
	}
	discount := int64(0)
	var promo *dbgen.GetPromoForRedemptionRow
	if input.PromoCode != "" {
		normalized, normalizeErr := commerce.NormalizePromoCode(input.PromoCode)
		if normalizeErr != nil {
			return OrderQuote{}, ErrPromoInvalid
		}
		lockedPromo, promoErr := queries.GetPromoForRedemption(ctx, normalized)
		if promoErr != nil {
			return OrderQuote{}, ErrPromoUnknown
		}
		if !input.autoOffer {
			if limitErr := dailyCodeLimit(ctx, queries, userID, lockedPromo.ID); limitErr != nil {
				return OrderQuote{}, limitErr
			}
		}
		eligible, eligibilityErr := queries.IsPromotionPlanEligible(ctx, dbgen.IsPromotionPlanEligibleParams{TargetPromotionID: lockedPromo.PromotionID, TargetPlanID: plan.PlanID})
		if eligibilityErr != nil || !eligible {
			return OrderQuote{}, ErrPromoIneligible
		}
		counts, countErr := queries.CountPromoRedemptions(ctx, dbgen.CountPromoRedemptionsParams{UserID: userID, PromoCodeID: lockedPromo.ID, PromotionID: lockedPromo.PromotionID})
		if countErr != nil {
			return OrderQuote{}, countErr
		}
		customerEligible, eligibilityErr := queries.CheckPromotionCustomerEligibility(ctx, dbgen.CheckPromotionCustomerEligibilityParams{Eligibility: lockedPromo.Eligibility, UserID: userID})
		if eligibilityErr != nil || !customerEligible.Valid || !customerEligible.Bool {
			return OrderQuote{}, ErrPromoIneligible
		}
		// A discount held to long periods leaves a shorter one at its price.
		if !commerce.PromotionCoversPeriod(lockedPromo.Eligibility, plan.DurationSeconds) {
			return OrderQuote{}, ErrPromoIneligible
		}
		limit := lockedPromo.PromotionRedemptionLimit
		if commerce.PromoLimitReached(optionalLimit(limit), optionalLimit(lockedPromo.RedemptionLimit), int(lockedPromo.PerCustomerLimit), int(counts.TotalCount), int(counts.CodeCount), int(counts.CustomerCount)) {
			return OrderQuote{}, ErrPromoExhausted
		}
		promotion := commerce.Promotion{Kind: lockedPromo.Kind, Value: lockedPromo.Value, AppliesTo: lockedPromo.AppliesTo, CustomerLimit: int(lockedPromo.PerCustomerLimit), RedemptionCount: int(counts.TotalCount), CustomerRedeemed: int(counts.CustomerCount)}
		if lockedPromo.Currency.Valid {
			promotion.Currency = lockedPromo.Currency.String
		}
		if lockedPromo.StartsAt.Valid {
			promotion.StartsAt = &lockedPromo.StartsAt.Time
		}
		if lockedPromo.EndsAt.Valid {
			promotion.EndsAt = &lockedPromo.EndsAt.Time
		}
		if limit.Valid {
			value := int(limit.Int32)
			promotion.RedemptionLimit = &value
		}
		price := commerce.Money{Amount: plan.AmountMinor - loyaltyMinor, Currency: plan.Currency}
		discountMoney, discountErr := promotion.Discount(store.clock(), input.CustomerID, uuidString(plan.PlanID), price)
		if discountErr != nil {
			return OrderQuote{}, ErrPromoIneligible
		}
		discount = discountMoney.Amount
		promo = &lockedPromo
	}
	squads, err := store.resolveSquads(ctx, queries, plan, input.SelectedSquadIDs, tier)
	if err != nil {
		return OrderQuote{}, err
	}
	// The server catalogue keeps a trial to its servers, refuses a full one,
	// and prices a chosen one; see servers.go.
	if squads, err = applyServerRules(ctx, queries, &plan, userID, input.Operation, squads, ownSeconds); err != nil {
		return OrderQuote{}, err
	}
	// Every squad the order would grant must still exist in the panel before
	// the customer is charged for it.
	if err = store.assertSquadsExist(ctx, squads); err != nil && input.Operation != "renewal" {
		return OrderQuote{}, err
	}
	// Add-ons bought with the plan cover the whole first period, so they are
	// charged at the catalog price with no proration.
	addons, addonMinor, err := store.priceInitialAddons(ctx, queries, plan, input)
	if err != nil {
		return OrderQuote{}, err
	}
	// The tier discounts add-ons by kind, separately from the plan.
	loyaltyMinor += addonLoyaltyDiscount(tier, held, addons)
	if loyaltyMinor > 0 {
		loyaltyCode = tier.Code
	}
	applicableWallet := wallet
	if input.SkipWallet {
		applicableWallet = 0
	}
	// A plan change that throws the current period away hands its unused
	// remainder back when the installation prorates changes. The credit lands
	// in the wallet at settlement and this order spends it first, so it counts
	// as wallet money whether or not the customer chose to spend their own.
	var credit *pendingCredit
	if changePolicy.ProratePlanChanges && commerce.ProratesRemainder(input.Operation, plan.UpgradePolicy, plan.DowngradePolicy) {
		if credit, err = store.planRemainder(ctx, queries, userID, input.SubscriptionID, plan.Currency); err != nil {
			return OrderQuote{}, err
		}
	}
	creditMinor := int64(0)
	if credit != nil {
		creditMinor = credit.credit.CreditMinor
	}
	// The discount applies to the plan, not to the add-ons, so the add-on total
	// is added after the promotion has been taken off the plan price.
	subtotal := plan.AmountMinor + addonMinor
	promoMinor := discount
	discount += loyaltyMinor
	domainOrder, err := commerce.NewOrder("", input.CustomerID, commerce.Money{Amount: subtotal, Currency: plan.Currency}, discount, applicableWallet+creditMinor)
	if err != nil {
		return OrderQuote{}, err
	}
	applied, toWallet := commerce.ApplyCredit(creditMinor, subtotal-discount)
	quote := OrderQuote{
		Plan: plan, DiscountMinor: discount, WalletBalance: wallet,
		WalletMinor: domainOrder.WalletMinor, ExternalMinor: domainOrder.ExternalMinor,
		SquadIDs: squads, AddonMinor: addonMinor, addons: addons, promo: promo,
		LoyaltyDiscountMinor: loyaltyMinor, LoyaltyTier: loyaltyCode, PromoDiscountMinor: promoMinor,
		CreditMinor: creditMinor, CreditAppliedMinor: applied, CreditToWalletMinor: toWallet,
		WalletFundsMinor: domainOrder.WalletMinor - applied, credit: credit,
	}
	if credit != nil {
		quote.CreditRemainingSeconds = int64(credit.credit.Remaining / time.Second)
	}
	return quote, nil
}

// resolveSquads validates the customer's squad choice against the plan version's
// selection policy and returns the final set the entitlement will carry.
func (store *Store) resolveSquads(ctx context.Context, queries *dbgen.Queries, plan dbgen.GetPlanVersionForOrderRow, selected []string, tier loyalty.Tier) ([]string, error) {
	policy := commerce.SquadPolicy{
		Selection: plan.SquadSelection,
		Included:  databaseutil.UUIDStrings(plan.RemnawaveSquadIds),
		Minimum:   int(plan.MinSelectableSquads),
	}
	if plan.MaxSelectableSquads.Valid {
		maximum := int(plan.MaxSelectableSquads.Int32)
		policy.Maximum = &maximum
	}
	if policy.Selection != "" && policy.Selection != "automatic" {
		offered, err := queries.ListPlanVersionSquads(ctx, plan.ID)
		if err != nil {
			return nil, err
		}
		policy.Offered = make([]string, 0, len(offered))
		for _, squad := range offered {
			policy.Offered = append(policy.Offered, uuidString(squad.SquadID))
		}
		// A group that restricts squads narrows what its members may choose.
		policy.Offered = tier.AllowedSquads(policy.Offered)
	}
	return policy.ResolveSquads(selected)
}

// CreateOrder opens an order, or returns the one its idempotency key already
// opened. Two requests with the same key at once — a double click, or renewal
// passes on several worker replicas — conflict inside their serializable
// transactions, and PostgreSQL aborts one of them. Running the loser again lets
// its idempotency check find the winner's order instead of reporting a failure.
func (store *Store) CreateOrder(ctx context.Context, input CreateOrderInput) (dbgen.Order, error) {
	var order dbgen.Order
	err := retrySerializable(ctx, func() error {
		var attemptErr error
		order, attemptErr = store.createOrder(ctx, input)
		return attemptErr
	})
	return order, err
}

func (store *Store) createOrder(ctx context.Context, input CreateOrderInput) (dbgen.Order, error) {
	userID, err := parseUUID(input.CustomerID)
	if err != nil {
		return dbgen.Order{}, fmt.Errorf("customer ID: %w", err)
	}
	planVersionID, err := parseUUID(input.PlanVersionID)
	if err != nil {
		return dbgen.Order{}, fmt.Errorf("plan version ID: %w", err)
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return dbgen.Order{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	if existing, existingErr := queries.GetOrderByIdempotency(ctx, dbgen.GetOrderByIdempotencyParams{UserID: userID, IdempotencyKey: input.IdempotencyKey}); existingErr == nil {
		spec, specErr := queries.GetOrderEntitlementSpec(ctx, existing.ID)
		if specErr != nil {
			return dbgen.Order{}, specErr
		}
		if spec.PlanVersionID != planVersionID || existing.Currency != input.Currency || existing.Operation != input.Operation {
			return dbgen.Order{}, errors.New("idempotency key was already used with different order parameters")
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return dbgen.Order{}, commitErr
		}
		return existing, nil
	} else if !errors.Is(existingErr, pgx.ErrNoRows) {
		return dbgen.Order{}, existingErr
	}
	if err = store.assertNotRestricted(ctx, queries, userID, "purchase"); err != nil {
		return dbgen.Order{}, err
	}
	if err = store.assertOperational(ctx, queries); err != nil {
		return dbgen.Order{}, err
	}
	quote, err := store.quote(ctx, queries, userID, planVersionID, input)
	if err != nil {
		return dbgen.Order{}, err
	}
	if input.WalletOnly && quote.ExternalMinor > 0 {
		return dbgen.Order{}, ErrWalletShort
	}
	plan, discount, promo := quote.Plan, quote.DiscountMinor, quote.promo
	subscriptionID, err := store.resolveSubscription(ctx, queries, userID, plan, input)
	if err != nil {
		return dbgen.Order{}, err
	}
	if err = store.assertOperationFits(ctx, queries, subscriptionID, plan, input.Operation); err != nil {
		return dbgen.Order{}, err
	}
	squadIDs, err := databaseutil.ParseUUIDs(quote.SquadIDs)
	if err != nil {
		return dbgen.Order{}, err
	}
	domainOrder := commerce.Order{WalletMinor: quote.WalletMinor, ExternalMinor: quote.ExternalMinor}
	state := string(commerce.OrderPending)
	if domainOrder.ExternalMinor == 0 {
		state = string(commerce.OrderPaid)
	}
	expiresAt := store.paymentDeadline(input.ExpiresAt, input.Provider)
	order, err := queries.CreateOrder(ctx, dbgen.CreateOrderParams{
		UserID: userID, State: state, Operation: input.Operation, Currency: plan.Currency,
		SubtotalMinor: plan.AmountMinor + quote.AddonMinor, DiscountMinor: discount,
		WalletMinor:   domainOrder.WalletMinor,
		ExternalMinor: domainOrder.ExternalMinor, IdempotencyKey: input.IdempotencyKey,
		ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
		SubscriptionID: subscriptionID, SelectedSquadIds: squadIDs,
		LoyaltyDiscountMinor: quote.LoyaltyDiscountMinor, LoyaltyTierCode: optionalText(quote.LoyaltyTier),
	})
	if err != nil {
		return dbgen.Order{}, err
	}
	// Add-ons bought with the plan are charged on this order, so one
	// confirmation is one payment rather than two.
	if order, err = recordOrderPeriod(ctx, queries, order, input, plan.DurationSeconds); err != nil {
		return dbgen.Order{}, err
	}
	if order, err = recordOrderTraffic(ctx, queries, order, input.TrafficGB); err != nil {
		return dbgen.Order{}, err
	}
	if err = store.insertAddonLines(ctx, queries, order.ID, quote.addons, expiresAt); err != nil {
		return dbgen.Order{}, err
	}
	if quote.credit != nil {
		// The remainder was priced against the subscription the order names;
		// one resolved differently would credit somebody else's days.
		if source, sourceErr := queries.GetEntitlement(ctx, quote.credit.entitlementID); sourceErr != nil || source.SubscriptionID != subscriptionID {
			return dbgen.Order{}, ErrSubscriptionUnknown
		}
		if err = recordOrderCredit(ctx, queries, order, quote.credit); err != nil {
			return dbgen.Order{}, err
		}
	}
	snapshot, _ := json.Marshal(map[string]any{
		"planCode": plan.Code, "planKind": plan.Kind, "version": plan.Version,
		"billingPeriod": plan.BillingPeriod, "durationSeconds": plan.DurationSeconds,
		"trafficAllowanceBytes": nullableInt8(plan.TrafficAllowanceBytes),
		"deviceLimit":           nullableInt4(plan.DeviceLimit), "squadIds": quote.SquadIDs,
		"planSquadIds":  databaseutil.UUIDStrings(plan.RemnawaveSquadIds),
		"upgradePolicy": plan.UpgradePolicy, "downgradePolicy": plan.DowngradePolicy,
		"cancellationPolicy": plan.CancellationPolicy,
	})
	if _, err = queries.InsertOrderLine(ctx, dbgen.InsertOrderLineParams{OrderID: order.ID, PlanID: plan.PlanID, PlanVersionID: plan.ID, UnitAmountMinor: plan.AmountMinor, Snapshot: snapshot}); err != nil {
		return dbgen.Order{}, err
	}
	if promo != nil {
		if _, err = queries.InsertPromoRedemption(ctx, dbgen.InsertPromoRedemptionParams{PromoCodeID: promo.ID, PromotionID: promo.PromotionID, UserID: userID, OrderID: order.ID, DiscountMinor: quote.PromoDiscountMinor}); err != nil {
			return dbgen.Order{}, err
		}
		// A personal offer behind this promotion is spent by this order.
		if offer, offerErr := queries.GetActiveOfferForPromotion(ctx, dbgen.GetActiveOfferForPromotionParams{UserID: userID, PromotionID: promo.PromotionID}); offerErr == nil {
			if _, err = queries.RedeemPersonalOffer(ctx, dbgen.RedeemPersonalOfferParams{OfferID: offer.ID, OrderID: order.ID}); err != nil {
				return dbgen.Order{}, err
			}
		} else if !errors.Is(offerErr, pgx.ErrNoRows) {
			return dbgen.Order{}, offerErr
		}
	}
	if plan.Kind == "trial" {
		// A trial is claimed in the same transaction as the order it belongs to,
		// so a duplicate tap or a concurrent update can never mint a second one.
		// A claim whose order closed unpaid is a claim that never happened, so
		// it is taken over rather than refused; a claim behind a live or paid
		// order stands.
		claimed, claimErr := queries.ClaimTrial(ctx, dbgen.ClaimTrialParams{UserID: userID, PlanID: plan.PlanID, OrderID: order.ID})
		if claimErr != nil {
			return dbgen.Order{}, claimErr
		}
		if claimed == 0 {
			return dbgen.Order{}, ErrTrialAlreadyClaimed
		}
	}
	if state == string(commerce.OrderPaid) {
		if err = store.settlePaidOrder(ctx, tx, queries, order, "wallet:"+input.IdempotencyKey); err != nil {
			return dbgen.Order{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return dbgen.Order{}, err
	}
	return order, nil
}

// paymentDeadline is when an order's payment window closes: the explicit
// instant a caller supplied, or now plus the window the provider warrants.
func (store *Store) paymentDeadline(explicit time.Time, provider string) time.Time {
	if !explicit.IsZero() {
		return explicit
	}
	return store.clock().Add(commerce.PaymentWindow(provider))
}

// ExtendOrderExpiry moves a pending order's payment window out to `until`, for
// a provider chosen after the order was created. It only ever lengthens the
// window — an order already open for longer keeps its deadline — and it
// refuses an order that is not pending, so a settled, cancelled, or already
// expired order is never reopened. A goods order is left alone: its deadline
// is the gateway quote's validity, and a stale quote must not be paid.
func (store *Store) ExtendOrderExpiry(ctx context.Context, orderID string, until time.Time) error {
	id, err := parseUUID(orderID)
	if err != nil {
		return err
	}
	_, err = dbgen.New(store.pool).ExtendOrderExpiry(ctx, dbgen.ExtendOrderExpiryParams{OrderID: id, ExpiresAt: pgtype.Timestamptz{Time: until, Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		// Not pending, or a goods order: nothing to extend, and nothing wrong.
		return nil
	}
	return err
}

func (store *Store) RecordProviderPayment(ctx context.Context, paymentIntentID, providerEventID string, amount commerce.Money, late bool) (dbgen.Order, string, error) {
	intentID, err := parseUUID(paymentIntentID)
	if err != nil {
		return dbgen.Order{}, "", err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return dbgen.Order{}, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	intent, err := queries.GetPaymentIntent(ctx, intentID)
	if err != nil {
		return dbgen.Order{}, "", err
	}
	order, err := queries.LockOrder(ctx, intent.OrderID)
	if err != nil {
		return dbgen.Order{}, "", err
	}
	if commerce.SettlementReplay(intent.Status, commerce.OrderState(order.State)) && amount.Currency == intent.Currency && amount.Amount == intent.AmountMinor {
		// The same charge, reported again: the payment.succeeded webhook that
		// follows a synchronous saved-method charge, or a webhook that lost the
		// race to the reconciler. It is recorded on the timeline and changes
		// nothing; raising a duplicate incident for it would page an operator on
		// every automatic renewal.
		details, _ := json.Marshal(map[string]any{"classification": commerce.ClassificationReplay, "previousState": order.State})
		if _, err = queries.InsertPaymentEvent(ctx, dbgen.InsertPaymentEventParams{PaymentIntentID: intent.ID, Type: paymentEventType(commerce.ClassificationReplay), PreviousStatus: pgtype.Text{String: intent.Status, Valid: true}, Status: pgtype.Text{String: "succeeded", Valid: true}, AmountMinor: pgtype.Int8{Int64: amount.Amount, Valid: true}, Currency: pgtype.Text{String: amount.Currency, Valid: true}, ProviderEventID: pgtype.Text{String: providerEventID, Valid: true}, Details: details}); err != nil {
			return dbgen.Order{}, "", err
		}
		if err = tx.Commit(ctx); err != nil {
			return dbgen.Order{}, "", err
		}
		return order, commerce.ClassificationReplay, nil
	}
	domainOrder := commerce.Order{ID: uuidString(order.ID), CustomerID: uuidString(order.UserID), State: commerce.OrderState(order.State), Subtotal: commerce.Money{Amount: order.SubtotalMinor, Currency: order.Currency}, DiscountMinor: order.DiscountMinor, WalletMinor: order.WalletMinor, ExternalMinor: order.ExternalMinor, PaidMinor: order.PaidMinor, RefundedMinor: order.RefundedMinor}
	updated, classification, applyErr := domainOrder.ApplyPayment(commerce.PaymentResult{Amount: amount, Late: late})
	// A wallet top-up owes nothing beyond the money itself, so a mismatch is
	// resolved by crediting exactly what arrived instead of parking the order in
	// a state that contradicts the payment.
	if applyErr == nil && order.Operation == "topup" && (classification == "overpayment" || classification == "underpayment") {
		updated.PaidMinor, updated.State = amount.Amount, commerce.OrderPaid
	}
	if applyErr == nil && updated.State == commerce.OrderPaid && order.WalletMinor > 0 {
		walletBalance, balanceErr := queries.GetWalletBalance(ctx, dbgen.GetWalletBalanceParams{UserID: order.UserID, Currency: order.Currency})
		if balanceErr != nil {
			return dbgen.Order{}, "", balanceErr
		}
		// A credit line still owed lands in the wallet in this transaction,
		// before the order spends it.
		credit, creditErr := store.creditablePending(ctx, queries, order)
		if creditErr != nil {
			return dbgen.Order{}, "", creditErr
		}
		if walletBalance+credit < order.WalletMinor {
			classification = "wallet_unavailable"
		}
	}
	if applyErr == nil && updated.State == commerce.OrderPaid && !commerce.BlocksSettlement(classification) {
		// Everything the order was checked against when it was opened may have
		// moved on while it sat closed. What can still be honoured is put
		// right here, inside the settling transaction; what cannot turns the
		// payment into one an operator resolves.
		order, classification, err = store.revalidateSettlement(ctx, queries, order, classification)
		if err != nil {
			return dbgen.Order{}, "", err
		}
	}
	// payment_events.type is a closed set. A payment after cancellation is
	// recorded as the late settlement it is, with the classification and the
	// order's previous state in the details so the timeline still says what
	// happened.
	eventType := paymentEventType(classification)
	details, _ := json.Marshal(map[string]any{"classification": classification, "previousState": order.State})
	if _, err = queries.InsertPaymentEvent(ctx, dbgen.InsertPaymentEventParams{PaymentIntentID: intent.ID, Type: eventType, PreviousStatus: pgtype.Text{String: intent.Status, Valid: true}, Status: pgtype.Text{String: "succeeded", Valid: true}, AmountMinor: pgtype.Int8{Int64: amount.Amount, Valid: true}, Currency: pgtype.Text{String: amount.Currency, Valid: true}, ProviderEventID: pgtype.Text{String: providerEventID, Valid: true}, Details: details}); err != nil {
		return dbgen.Order{}, "", err
	}
	settles := updated.State == commerce.OrderPaid
	if applyErr != nil || !settles || commerce.BlocksSettlement(classification) {
		// Money arrived and the order did not settle. Nothing automatic
		// resolves that, so the operator is told inside the same commit.
		if commerce.NeedsOperator(classification) {
			store.notifyPaymentAttention(ctx, queries, intent, order, amount, classification)
		}
		if err = tx.Commit(ctx); err != nil {
			return dbgen.Order{}, "", err
		}
		return order, classification, applyErr
	}
	if classification == commerce.ClassificationPaidAfterCancellation {
		// It settles — the customer paid — but they had been told nothing
		// would be charged, so an operator sees it rather than discovering it
		// from a complaint.
		store.notifyPaymentAttention(ctx, queries, intent, order, amount, classification)
	}
	if _, err = queries.UpdatePaymentIntentStatus(ctx, dbgen.UpdatePaymentIntentStatusParams{PaymentIntentID: intent.ID, Status: "succeeded"}); err != nil {
		return dbgen.Order{}, "", err
	}
	order, err = queries.UpdateOrderPayment(ctx, dbgen.UpdateOrderPaymentParams{OrderID: order.ID, State: string(updated.State), PaidMinor: updated.PaidMinor})
	if err != nil {
		return dbgen.Order{}, "", err
	}
	if domainOrder.State == commerce.OrderCancelled || domainOrder.State == commerce.OrderExpired {
		if err = respendOffer(ctx, tx, order.ID); err != nil {
			return dbgen.Order{}, "", err
		}
	}
	if err = store.settlePaidOrder(ctx, tx, queries, order, "payment:"+providerEventID); err != nil {
		return dbgen.Order{}, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return dbgen.Order{}, "", err
	}
	// A settled top-up releases a saved cart. This runs after the commit on
	// purpose: a cart failure must never roll back a payment that was received.
	if order.Operation == "topup" {
		if _, cartErr := store.TryPurchaseCart(context.WithoutCancel(ctx), uuidString(order.UserID)); cartErr != nil {
			store.options.Logger.Warn("deferred cart purchase after top-up failed", "error", cartErr, "order_id", uuidString(order.ID))
		}
	}
	return order, classification, nil
}

// paymentEventType maps a classification onto the closed set of
// payment_events.type values.
func paymentEventType(classification string) string {
	switch classification {
	case commerce.ClassificationPaid:
		return "status_changed"
	case commerce.ClassificationCurrency:
		return "amount_mismatch"
	case commerce.ClassificationPaidAfterCancellation, commerce.ClassificationSubscriptionUnavailable,
		commerce.ClassificationLimitExceeded, commerce.ClassificationStaleQuote:
		// Only a closed order can reach these, so each is a late payment
		// whose details name what kept it from settling.
		return "late"
	case commerce.ClassificationReplay:
		return "reconciled"
	default:
		return classification
	}
}

// notifyPaymentAttention queues an incident notice for a payment an operator
// has to look at. It carries identifiers, the classification, and the amount
// class — never a provider payload or customer content — and is deduplicated
// per intent and classification, so a replayed webhook adds nothing.
func (store *Store) notifyPaymentAttention(ctx context.Context, queries *dbgen.Queries, intent dbgen.PaymentIntent, order dbgen.Order, amount commerce.Money, classification string) {
	store.notifyOperator(ctx, queries, "incident", "payment:"+uuidString(intent.ID)+":"+classification, map[string]any{
		"orderId": uuidString(order.ID), "provider": intent.Provider, "operation": order.Operation,
		"classification": classification, "currency": amount.Currency, "amountMinor": amount.Amount,
		"status": "payment_needs_attention", "reason": "order_" + order.State,
	})
}

func (store *Store) RecordRefund(ctx context.Context, paymentIntentID, refundID, idempotencyKey string, amount commerce.Money) (dbgen.Order, error) {
	intentID, err := parseUUID(paymentIntentID)
	if err != nil {
		return dbgen.Order{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return dbgen.Order{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	intent, err := queries.GetPaymentIntent(ctx, intentID)
	if err != nil {
		return dbgen.Order{}, err
	}
	order, err := queries.LockOrder(ctx, intent.OrderID)
	if err != nil {
		return dbgen.Order{}, err
	}
	if _, existingErr := queries.GetLedgerTransactionByIdempotency(ctx, idempotencyKey); existingErr == nil {
		return order, tx.Commit(ctx)
	} else if !errors.Is(existingErr, pgx.ErrNoRows) {
		return dbgen.Order{}, existingErr
	}
	if amount.Currency != order.Currency || amount.Amount <= 0 || order.RefundedMinor+amount.Amount > order.ExternalMinor {
		return dbgen.Order{}, errors.New("refund exceeds paid amount")
	}
	refunded := order.RefundedMinor + amount.Amount
	state := string(commerce.OrderPartiallyRefunded)
	if refunded == order.PaidMinor {
		state = string(commerce.OrderRefunded)
	}
	transaction, err := queries.CreateLedgerTransaction(ctx, dbgen.CreateLedgerTransactionParams{Type: "refund", ReferenceType: "refund", ReferenceID: refundID, IdempotencyKey: idempotencyKey})
	if err != nil {
		return dbgen.Order{}, err
	}
	if _, err = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "platform_clearing", Currency: amount.Currency, AmountMinor: -amount.Amount}); err != nil {
		return dbgen.Order{}, err
	}
	if _, err = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "provider_clearing", Currency: amount.Currency, AmountMinor: amount.Amount}); err != nil {
		return dbgen.Order{}, err
	}
	order, err = queries.UpdateOrderRefund(ctx, dbgen.UpdateOrderRefundParams{OrderID: order.ID, State: state, RefundedMinor: refunded})
	if err != nil {
		return dbgen.Order{}, err
	}
	// What the money bought is given back in the same commit as the money, so
	// a refund can never leave both the refund and the access standing.
	reversal, err := store.reverseRefundedOrder(ctx, tx, queries, order, refundID, amount)
	if err != nil {
		return dbgen.Order{}, err
	}
	notice := map[string]any{
		"orderId": uuidString(order.ID), "currency": amount.Currency,
		"amountMinor": amount.Amount, "status": state, "operation": order.Operation,
	}
	for key, value := range reversal {
		notice[key] = value
	}
	store.notifyOperator(ctx, queries, "refund", "refund:"+refundID, notice)
	return order, tx.Commit(ctx)
}

func (store *Store) AdjustWallet(ctx context.Context, customerID, currency string, amount int64, kind, reference, idempotencyKey, reason, actorID string) error {
	if reason == "" || actorID == "" || amount == 0 {
		return errors.New("operator adjustment requires amount, reason, and actor")
	}
	if kind != "credit" && kind != "debit" && kind != "referral_reward" && kind != "correction" && kind != "expiration" {
		return errors.New("unsupported wallet adjustment type")
	}
	if (kind == "credit" || kind == "referral_reward") && amount < 0 || (kind == "debit" || kind == "expiration") && amount > 0 {
		return errors.New("wallet adjustment amount has the wrong sign for its type")
	}
	userID, err := parseUUID(customerID)
	if err != nil {
		return err
	}
	entries := []commerce.LedgerEntry{
		{AccountType: "customer_wallet", CustomerID: customerID, Currency: currency, AmountMinor: amount},
		{AccountType: "platform_clearing", Currency: currency, AmountMinor: -amount},
	}
	if err := commerce.ValidateLedger(entries); err != nil {
		return err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	if _, existingErr := queries.GetLedgerTransactionByIdempotency(ctx, idempotencyKey); existingErr == nil {
		existing, entryErr := queries.GetLedgerTransactionByIdempotency(ctx, idempotencyKey)
		if entryErr != nil || existing.Type != kind || existing.ReferenceID != reference || existing.ActorID.String != actorID {
			return errors.New("idempotency key was already used with different wallet parameters")
		}
		entries, entryErr := queries.ListLedgerEntriesByTransaction(ctx, existing.ID)
		if entryErr != nil {
			return entryErr
		}
		matched := false
		for _, entry := range entries {
			if entry.AccountType == "customer_wallet" && entry.UserID == userID && entry.Currency == currency && entry.AmountMinor == amount {
				matched = true
			}
		}
		if !matched {
			return errors.New("idempotency key was already used with different wallet parameters")
		}
		return tx.Commit(ctx)
	} else if !errors.Is(existingErr, pgx.ErrNoRows) {
		return existingErr
	}
	if amount < 0 {
		balance, balanceErr := queries.GetWalletBalance(ctx, dbgen.GetWalletBalanceParams{UserID: userID, Currency: currency})
		if balanceErr != nil {
			return balanceErr
		}
		if balance+amount < 0 {
			return errors.New("wallet adjustment would create a negative balance")
		}
	}
	transaction, err := queries.CreateLedgerTransaction(ctx, dbgen.CreateLedgerTransactionParams{Type: kind, ReferenceType: "operator_adjustment", ReferenceID: reference, IdempotencyKey: idempotencyKey, Reason: pgtype.Text{String: reason, Valid: true}, ActorID: pgtype.Text{String: actorID, Valid: true}})
	if err != nil {
		return err
	}
	if _, err = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "customer_wallet", UserID: userID, Currency: currency, AmountMinor: amount}); err != nil {
		return err
	}
	if _, err = queries.InsertLedgerEntry(ctx, dbgen.InsertLedgerEntryParams{TransactionID: transaction.ID, AccountType: "platform_clearing", Currency: currency, AmountMinor: -amount}); err != nil {
		return err
	}
	metadata, _ := json.Marshal(map[string]any{"amountMinor": amount, "currency": currency})
	if _, err = queries.InsertAuditEvent(ctx, dbgen.InsertAuditEventParams{ActorType: "operator", ActorID: pgtype.Text{String: actorID, Valid: true}, Action: "wallet.adjusted", Category: "financial", Outcome: "success", TargetType: "customer", TargetID: customerID, Reason: pgtype.Text{String: reason, Valid: true}, Metadata: metadata}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// settlePaidOrder turns a paid order into the state it bought. It runs inside
// the transaction that recorded the payment, so the ledger movement, the
// entitlement, and the durable fulfillment job all commit together or not at
// all.
func (store *Store) settlePaidOrder(ctx context.Context, tx pgx.Tx, queries *dbgen.Queries, order dbgen.Order, idempotencyKey string) error {
	// Paying for anything on a subscription ends its limited access period.
	if err := store.restoreLimitedAccess(ctx, tx, queries, order, idempotencyKey); err != nil {
		return err
	}
	switch order.Operation {
	case "topup":
		// A top-up buys nothing but credit, so it never creates an entitlement
		// and never qualifies a referral; it can earn the inviter a commission
		// when the programme counts top-ups.
		if err := store.creditTopUp(ctx, queries, order, idempotencyKey); err != nil {
			return err
		}
		return store.grantReferralCommission(ctx, tx, queries, order)
	case "traffic_reset":
		return store.settleTrafficReset(ctx, tx, queries, order, idempotencyKey)
	case OperationTrafficChange, OperationDeviceReduction, OperationSquadRemoval:
		return store.settleCapacityChange(ctx, tx, queries, order, idempotencyKey)
	case "addon":
		if err := store.recordOrderRevenue(ctx, queries, order, idempotencyKey); err != nil {
			return err
		}
		return store.applyOrderAddons(ctx, tx, queries, order, idempotencyKey)
	case "goods":
		// A shop purchase is not a subscription: it creates a delivery, not an
		// entitlement, and nothing is pushed to Remnawave.
		return store.settleGoodsOrder(ctx, queries, order, idempotencyKey)
	case "gift":
		// A gift creates nothing for the buyer. What it produces belongs to
		// whoever claims the code, and it is produced then.
		return store.settleGiftOrder(ctx, queries, order, idempotencyKey)
	}
	if !order.SubscriptionID.Valid {
		// Every path that settles a subscription order resolves its target
		// first. Reaching here without one means a caller skipped that, and
		// the entitlement would land on whatever the customer holds.
		return errNoSubscription
	}
	// A prorated change's credit reaches the wallet before the order's own
	// payment spends it.
	if err := store.postOrderCredit(ctx, queries, order); err != nil {
		return err
	}
	if err := store.recordOrderRevenue(ctx, queries, order, idempotencyKey); err != nil {
		return err
	}
	spec, err := queries.GetOrderEntitlementSpec(ctx, order.ID)
	if err != nil {
		return err
	}
	startsAt := store.clock().UTC()
	changePolicy, err := store.changePolicy(ctx, queries)
	if err != nil {
		return err
	}
	upgradePolicy, err := store.upgradePolicyFor(ctx, queries, order, spec.UpgradePolicy, changePolicy)
	if err != nil {
		return err
	}
	currentEndsAt, err := store.orderChangeBase(ctx, tx, queries, order, spec.DowngradePolicy, startsAt, idempotencyKey)
	if err != nil {
		return err
	}
	period := time.Duration(spec.DurationSeconds) * time.Second
	if order.PeriodSeconds.Valid {
		// The order bought a period other than the version's own.
		period = time.Duration(order.PeriodSeconds.Int64) * time.Second
	}
	schedule, err := commerce.ScheduleEntitlement(startsAt, period, order.Operation, upgradePolicy, spec.DowngradePolicy, currentEndsAt)
	if err != nil {
		return err
	}
	// The order carries the squad set the customer confirmed. A plan whose
	// squads are assigned automatically leaves it empty and falls back to the
	// plan version's own set.
	squadIDs := order.SelectedSquadIds
	if len(squadIDs) == 0 {
		squadIDs = spec.RemnawaveSquadIds
	}
	entitlement, err := queries.CreateEntitlement(ctx, dbgen.CreateEntitlementParams{UserID: order.UserID, OrderID: order.ID, PlanVersionID: spec.PlanVersionID, StartsAt: pgtype.Timestamptz{Time: schedule.StartsAt, Valid: true}, EndsAt: pgtype.Timestamptz{Time: schedule.EndsAt, Valid: true}, TrafficAllowanceBytes: orderTrafficAllowance(order, spec.TrafficAllowanceBytes), DeviceLimit: spec.DeviceLimit, RemnawaveSquadIds: squadIDs, SubscriptionID: order.SubscriptionID})
	if err != nil {
		return err
	}
	// Add-ons bought with the plan are folded into the entitlement before the
	// desired state is computed, so provisioning pushes one combined result.
	if entitlement, err = store.applyAddonLines(ctx, queries, order, entitlement); err != nil {
		return err
	}
	desired, _ := json.Marshal(map[string]any{"effectiveAt": schedule.EffectiveAt, "endsAt": schedule.EndsAt, "trafficAllowanceBytes": nullableInt8(entitlement.TrafficAllowanceBytes), "deviceLimit": nullableInt4(entitlement.DeviceLimit), "squadIds": databaseutil.UUIDStrings(entitlement.RemnawaveSquadIds), "resetTraffic": changePolicy.ResetsTraffic(order.Operation), "resetDevices": changePolicy.ResetsDevices(order.Operation)})
	operation, err := queries.CreateFulfillmentOperation(ctx, dbgen.CreateFulfillmentOperationParams{EntitlementID: entitlement.ID, Operation: "create", IdempotencyKey: "order:" + uuidString(order.ID) + ":fulfill", CorrelationID: idempotencyKey, DesiredState: desired})
	if err != nil {
		return err
	}
	if _, err = queries.InsertOutboxEvent(ctx, dbgen.InsertOutboxEventParams{Topic: "order.paid", Payload: []byte(fmt.Sprintf(`{"orderId":%q,"entitlementId":%q}`, uuidString(order.ID), uuidString(entitlement.ID)))}); err != nil {
		return err
	}
	store.notifyOperator(ctx, queries, operatorKindForOrder(order.Operation), "order:"+uuidString(order.ID), map[string]any{
		"orderId": uuidString(order.ID), "subscriptionId": uuidStringOrEmpty(order.SubscriptionID),
		"operation": order.Operation, "currency": order.Currency, "amountMinor": order.PaidMinor,
	})
	// Referral rewards are granted in the same transaction as the settlement
	// that qualified them, so a retried webhook can never credit twice.
	program, err := store.referralProgram(ctx, tx)
	if err != nil {
		return err
	}
	if err = store.grantReferralRewards(ctx, tx, queries, order, program); err != nil {
		return err
	}
	if err = store.grantReferralCommission(ctx, tx, queries, order); err != nil {
		return err
	}
	return store.enqueue(ctx, tx, uuidString(operation.ID))
}

// changeBase is the end the subscription's current entitlement gives a change
// to build on, or nil when there is none. A paused entitlement contributes the
// time it was preserving, measured from now, so an extension bought while
// paused resumes the subscription with exactly those days plus the new period;
// the paused row is then superseded by the new entitlement's provisioning.
func (store *Store) changeBase(ctx context.Context, queries *dbgen.Queries, userID, subscriptionID pgtype.UUID, now time.Time) (*time.Time, error) {
	current, err := queries.GetLatestEntitlementForChange(ctx, dbgen.GetLatestEntitlementForChangeParams{UserID: userID, SubscriptionID: subscriptionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	base := commerce.EffectiveEndsAt(now, current.EndsAt.Time, current.PausedAt.Time)
	return &base, nil
}

// orderChangeBase is changeBase for a settling order, with the one case a
// paused entitlement cannot simply lend its remainder to.
//
// Every other change starts now and builds on the paused remainder measured
// from now, which is exactly what a resume would give back. An at_expiry
// downgrade instead starts *at* the base and waits for it. Built on a paused
// entitlement, it would sit behind a subscription that stays disabled: the
// frozen days would run out with the customer locked out, and the downgrade's
// own provisioning would then supersede the paused row. Paid changes resume a
// paused subscription — the documented rule — so this one resumes it now, in
// the settling transaction, and the downgrade takes effect when the resumed
// period ends.
func (store *Store) orderChangeBase(ctx context.Context, tx pgx.Tx, queries *dbgen.Queries, order dbgen.Order, downgradePolicy string, now time.Time, correlationID string) (*time.Time, error) {
	current, err := queries.GetLatestEntitlementForChange(ctx, dbgen.GetLatestEntitlementForChangeParams{UserID: order.UserID, SubscriptionID: order.SubscriptionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if current.Status == "paused" && commerce.DefersBehindCurrent(order.Operation, downgradePolicy) {
		if current, err = store.resumeForDeferredChange(ctx, tx, queries, current, order, correlationID); err != nil {
			return nil, err
		}
	}
	base := commerce.EffectiveEndsAt(now, current.EndsAt.Time, current.PausedAt.Time)
	return &base, nil
}

// resumeForDeferredChange resumes a paused entitlement exactly as an operator's
// resume does — the clock restarts with the time the pause preserved — and
// queues the matching `resume` for Remnawave in the same transaction.
func (store *Store) resumeForDeferredChange(ctx context.Context, tx pgx.Tx, queries *dbgen.Queries, paused dbgen.Entitlement, order dbgen.Order, correlationID string) (dbgen.Entitlement, error) {
	resumed, err := queries.ResumeEntitlement(ctx, paused.ID)
	if err != nil {
		return dbgen.Entitlement{}, err
	}
	desired, err := json.Marshal(map[string]any{
		"effectiveAt": store.clock().UTC(), "endsAt": resumed.EndsAt.Time,
		"trafficAllowanceBytes": nullableInt8(resumed.TrafficAllowanceBytes),
		"deviceLimit":           nullableInt4(resumed.DeviceLimit),
		"squadIds":              databaseutil.UUIDStrings(resumed.RemnawaveSquadIds),
	})
	if err != nil {
		return dbgen.Entitlement{}, err
	}
	operation, err := queries.CreateFulfillmentOperation(ctx, dbgen.CreateFulfillmentOperationParams{
		EntitlementID: resumed.ID, Operation: "resume",
		IdempotencyKey: "order:" + uuidString(order.ID) + ":resume", CorrelationID: correlationID,
		DesiredState: desired,
	})
	if err != nil {
		return dbgen.Entitlement{}, err
	}
	if store.enqueue != nil {
		if err = store.enqueue(ctx, tx, uuidString(operation.ID)); err != nil {
			return dbgen.Entitlement{}, err
		}
	}
	return resumed, nil
}

func parseUUID(value string) (pgtype.UUID, error) {
	var result pgtype.UUID
	if err := result.Scan(value); err != nil {
		return pgtype.UUID{}, err
	}
	if !result.Valid {
		return pgtype.UUID{}, errors.New("invalid UUID")
	}
	return result, nil
}

func uuidString(value pgtype.UUID) string {
	b := value.Bytes
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func nullableInt8(value pgtype.Int8) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func nullableInt4(value pgtype.Int4) any {
	if !value.Valid {
		return nil
	}
	return value.Int32
}
