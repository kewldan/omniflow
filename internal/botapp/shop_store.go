package botapp

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/goods"
)

// ShopProduct is one catalog entry as the customer sees it.
//
// `PriceMinor` is only meaningful once a quote has been taken: an operator who
// publishes a fixed price has one immediately, while a product priced off a
// live provider rate has none until the provider is asked. `PriceKnown` says
// which, so the catalog can show "from" pricing rather than a fabricated
// number.
type ShopProduct struct {
	ID             string
	Code           string
	Kind           string
	DurationMonths int
	StarQuantity   int
	Name           string
	Description    string
	Currency       string
	PriceMinor     int64
	PriceKnown     bool
	ProviderSlug   string
	QuoteTTL       time.Duration
	MarkupBPS      int
	Rounding       string
	FixedMinor     *int64
	// UnitMinor is the operator's fixed price per Star.
	UnitMinor *int64
	// MinStars and MaxStars bound a custom-amount Stars product, whose
	// customer picks how many to buy; Presets are the one-tap amounts.
	MinStars int
	MaxStars int
	Presets  []int
}

// CustomAmount reports a Stars product whose customer picks the amount.
func (product ShopProduct) CustomAmount() bool {
	return product.Kind == goods.KindTelegramStars && product.StarQuantity == 0 && product.MaxStars > 0
}

// SteamTopUp reports a Steam top-up product, whose customer picks how many
// dollars to add to a Steam login.
func (product ShopProduct) SteamTopUp() bool {
	return product.Kind == goods.KindSteamTopUp && product.StarQuantity == 0 && product.MaxStars > 0
}

// Pack reports a product bought as it is — Premium or a fixed Stars pack —
// rather than as an amount the customer chooses in its own flow.
func (product ShopProduct) Pack() bool {
	return !product.CustomAmount() && product.Kind != goods.KindSteamTopUp
}

// OperatorPriced reports a price the operator set rather than one derived
// from a provider quote. Only such a purchase may be bought unattended after
// a top-up.
func (product ShopProduct) OperatorPriced() bool { return product.PricingRule().OperatorPriced() }

// ShopProducts lists the visible catalog in the customer's language.
//
// A product with no localization for the requested locale falls back to its
// code rather than being hidden: an operator who added a product and has not
// translated it yet should see it in the bot and notice, not have it silently
// disappear for half their customers.
func (store *PostgresStore) ShopProducts(
	ctx context.Context, locale Locale,
) ([]ShopProduct, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT p.id::text, p.code, p.provider_slug, p.kind,
		       COALESCE(p.duration_months, 0), COALESCE(p.star_quantity, 0),
		       COALESCE(l.name, p.code), COALESCE(l.description, ''),
		       r.currency, r.markup_bps, r.rounding, r.fixed_amount_minor, r.quote_ttl_seconds,
		       r.unit_price_minor, COALESCE(p.min_star_quantity, 0), COALESCE(p.max_star_quantity, 0),
		       p.star_presets
		FROM goods_products p
		JOIN goods_pricing r ON r.product_id = p.id
		JOIN goods_providers g ON g.slug = p.provider_slug AND g.enabled
		LEFT JOIN goods_product_localizations l ON l.product_id = p.id AND l.locale = $1
		WHERE p.visible AND p.archived_at IS NULL
		ORDER BY p.kind, p.sort_order, p.code`, string(locale))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	products := make([]ShopProduct, 0, 16)
	for rows.Next() {
		var (
			product     ShopProduct
			duration    int32
			quantity    int32
			fixedMinor  *int64
			quoteTTLSec int32
			minStars    int32
			maxStars    int32
			presets     []int32
		)
		if err := rows.Scan(&product.ID, &product.Code, &product.ProviderSlug, &product.Kind,
			&duration, &quantity, &product.Name, &product.Description,
			&product.Currency, &product.MarkupBPS, &product.Rounding,
			&fixedMinor, &quoteTTLSec, &product.UnitMinor, &minStars, &maxStars, &presets); err != nil {
			return nil, err
		}
		product.DurationMonths, product.StarQuantity = int(duration), int(quantity)
		product.MinStars, product.MaxStars = int(minStars), int(maxStars)
		for _, preset := range presets {
			product.Presets = append(product.Presets, int(preset))
		}
		product.FixedMinor = fixedMinor
		product.QuoteTTL = time.Duration(quoteTTLSec) * time.Second
		if fixedMinor != nil {
			product.PriceMinor, product.PriceKnown = *fixedMinor, true
		}
		if product.UnitMinor != nil && product.StarQuantity > 0 {
			product.PriceMinor, product.PriceKnown = *product.UnitMinor*int64(product.StarQuantity), true
		}
		products = append(products, product)
	}
	return products, rows.Err()
}

// ShopProduct reads one visible product.
func (store *PostgresStore) ShopProduct(
	ctx context.Context, locale Locale, productID string,
) (ShopProduct, bool, error) {
	products, err := store.ShopProducts(ctx, locale)
	if err != nil {
		return ShopProduct{}, false, err
	}
	for _, product := range products {
		if product.ID == productID {
			return product, true, nil
		}
	}
	return ShopProduct{}, false, nil
}

// PricingRule converts a catalog entry into the domain pricing rule.
func (product ShopProduct) PricingRule() goods.PricingRule {
	return goods.PricingRule{
		Currency: product.Currency, MarkupBPS: product.MarkupBPS,
		Rounding: product.Rounding, FixedAmountMinor: product.FixedMinor,
		UnitPriceMinor: product.UnitMinor, QuoteTTL: product.QuoteTTL,
	}
}

// ShopOrder is one of the customer's shop purchases.
//
// `DeliveryStatus` is the honest state of the goods rather than of the payment:
// a paid order whose delivery is still in flight reads as delivering, and one
// an operator is reviewing reads as under review, because "paid" would tell the
// customer nothing about whether their Stars arrived.
type ShopOrder struct {
	OrderID         string
	ProductName     string
	Kind            string
	Quantity        int
	Recipient       string
	RecipientIsSelf bool
	PriceMinor      int64
	Currency        string
	Status          string
	DeliveryStatus  string
	CreatedAt       time.Time
	Estimate        *ShopDeliveryEstimate
}

// ShopDeliveryEstimate is how long recent confirmed Fragment Stars purchases
// took. Durations only; never another customer's or order's identity.
type ShopDeliveryEstimate struct {
	LastDelaySeconds int64
	LastConfirmedAt  time.Time
	TypicalSeconds   int64
	SampleSize       int
}

// ShopOrders lists the customer's shop history, newest first.
func (store *PostgresStore) ShopOrders(
	ctx context.Context, customerID string, locale Locale, limit int,
) ([]ShopOrder, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT g.order_id::text, COALESCE(l.name, p.code), p.kind, g.quantity,
		       g.recipient_username, g.recipient_is_self, g.quoted_price_minor, g.currency,
		       g.status, COALESCE(d.status, ''), g.created_at
		FROM goods_orders g
		JOIN goods_products p ON p.id = g.product_id
		LEFT JOIN goods_product_localizations l ON l.product_id = p.id AND l.locale = $2
		LEFT JOIN goods_deliveries d ON d.order_id = g.order_id
		WHERE g.user_id = $1::uuid
		ORDER BY g.created_at DESC
		LIMIT $3`, customerID, string(locale), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	orders := make([]ShopOrder, 0, limit)
	for rows.Next() {
		var order ShopOrder
		var quantity int32
		if err := rows.Scan(&order.OrderID, &order.ProductName, &order.Kind, &quantity,
			&order.Recipient, &order.RecipientIsSelf, &order.PriceMinor, &order.Currency,
			&order.Status, &order.DeliveryStatus, &order.CreatedAt); err != nil {
			return nil, err
		}
		order.Quantity = int(quantity)
		orders = append(orders, order)
	}
	return orders, rows.Err()
}

// ShopOrderFor reads one of the customer's shop orders.
//
// The customer identifier is part of the predicate rather than checked
// afterwards: the order identifier arrives in callback data, which the customer
// controls, and a query that can only return their own rows cannot be tricked
// into returning somebody else's.
func (store *PostgresStore) ShopOrderFor(
	ctx context.Context, customerID, orderID string, locale Locale,
) (ShopOrder, bool, error) {
	var order ShopOrder
	var quantity int32
	err := store.pool.QueryRow(ctx, `
		SELECT g.order_id::text, COALESCE(l.name, p.code), p.kind, g.quantity,
		       g.recipient_username, g.recipient_is_self, g.quoted_price_minor, g.currency,
		       g.status, COALESCE(d.status, ''), g.created_at
		FROM goods_orders g
		JOIN goods_products p ON p.id = g.product_id
		LEFT JOIN goods_product_localizations l ON l.product_id = p.id AND l.locale = $3
		LEFT JOIN goods_deliveries d ON d.order_id = g.order_id
		WHERE g.user_id = $1::uuid AND g.order_id = $2::uuid`,
		customerID, orderID, string(locale)).
		Scan(&order.OrderID, &order.ProductName, &order.Kind, &quantity,
			&order.Recipient, &order.RecipientIsSelf, &order.PriceMinor, &order.Currency,
			&order.Status, &order.DeliveryStatus, &order.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ShopOrder{}, false, nil
	}
	if err != nil {
		return ShopOrder{}, false, err
	}
	order.Quantity = int(quantity)
	if order.Kind == goods.KindTelegramStars && order.DeliveryStatus == "confirming" {
		order.Estimate, _ = store.shopDeliveryEstimate(ctx)
	}
	return order, true, nil
}

// shopDeliveryEstimate mirrors accountshop's rule: only recent confirmed
// Fragment Stars purchases inform the estimate.
func (store *PostgresStore) shopDeliveryEstimate(ctx context.Context) (*ShopDeliveryEstimate, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT accepted_at, delivered_at
		FROM goods_deliveries d
		JOIN goods_orders g ON g.order_id = d.order_id
		JOIN goods_products p ON p.id = g.product_id
		WHERE d.provider_slug = 'fragment_direct'
		  AND p.kind = 'telegram_stars'
		  AND d.status = 'delivered' AND NOT d.dry_run
		  AND d.accepted_at IS NOT NULL AND d.delivered_at IS NOT NULL
		  AND d.delivered_at >= now() - interval '24 hours'
		ORDER BY d.delivered_at DESC
		LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sample struct {
		accepted, delivered time.Time
	}
	var samples []sample
	for rows.Next() {
		var item sample
		if err := rows.Scan(&item.accepted, &item.delivered); err != nil {
			return nil, err
		}
		samples = append(samples, item)
	}
	if err := rows.Err(); err != nil || len(samples) == 0 {
		return nil, err
	}
	if time.Since(samples[0].delivered) > 6*time.Hour {
		return nil, nil
	}
	durations := make([]int64, 0, len(samples))
	for _, item := range samples {
		durations = append(durations, int64(item.delivered.Sub(item.accepted).Seconds()))
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	return &ShopDeliveryEstimate{
		LastDelaySeconds: int64(samples[0].delivered.Sub(samples[0].accepted).Seconds()),
		LastConfirmedAt:  samples[0].delivered.UTC(),
		TypicalSeconds:   durations[len(durations)/2],
		SampleSize:       len(samples),
	}, nil
}

// SentGift is one gift the customer bought, as the sender sees it.
//
// The code hint is the last four characters. It lets a sender tell two of their
// own gifts apart and is not enough for anybody to redeem one; the code itself
// was never stored.
type SentGift struct {
	ID        string
	Kind      string
	Status    string
	CodeHint  string
	Currency  string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// GiftByOrder reads the gift a customer's order bought, so the order screen can
// say what became of it. Ownership is part of the predicate: the order
// identifier arrives in callback data.
func (store *PostgresStore) GiftByOrder(ctx context.Context, customerID, orderID string) (SentGift, bool, error) {
	var gift SentGift
	err := store.pool.QueryRow(ctx,
		`SELECT id::text, kind, status, code_hint, currency, expires_at, created_at
		 FROM gifts WHERE sender_user_id = $1::uuid AND order_id = $2::uuid`, customerID, orderID).
		Scan(&gift.ID, &gift.Kind, &gift.Status, &gift.CodeHint, &gift.Currency, &gift.ExpiresAt, &gift.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SentGift{}, false, nil
	}
	if err != nil {
		return SentGift{}, false, err
	}
	return gift, true, nil
}

// GiftsSent lists the customer's own gifts, newest first.
func (store *PostgresStore) GiftsSent(
	ctx context.Context, customerID string, limit int,
) ([]SentGift, error) {
	rows, err := store.pool.Query(ctx,
		`SELECT id::text, kind, status, code_hint, currency, expires_at, created_at
		 FROM gifts WHERE sender_user_id = $1::uuid
		 ORDER BY created_at DESC LIMIT $2`, customerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sent := make([]SentGift, 0, limit)
	for rows.Next() {
		var gift SentGift
		if err := rows.Scan(&gift.ID, &gift.Kind, &gift.Status, &gift.CodeHint,
			&gift.Currency, &gift.ExpiresAt, &gift.CreatedAt); err != nil {
			return nil, err
		}
		sent = append(sent, gift)
	}
	return sent, rows.Err()
}

// ErrShopReviewGone is returned for a review that expired, never existed, or
// belongs to somebody else. The three look the same from outside on purpose.
var ErrShopReviewGone = errors.New("shop review is gone")

// ShopReview is one rendering of the digital-goods review screen: the product
// and the recipient the customer was shown above the button that pays.
type ShopReview struct {
	ID        string
	ProductID string
	Recipient string
}

// OpenShopReview records a review screen and returns its identifier, which is
// all the screen's buttons carry. Telegram limits callback data to 64 bytes,
// and a product identifier and a username together do not fit in it.
//
// The customer's expired reviews are cleared in the same statement, so the
// table holds at most a day of one customer's screens between retention runs.
func (store *PostgresStore) OpenShopReview(ctx context.Context, customerID, productID, recipient string) (string, error) {
	var reviewID string
	err := store.pool.QueryRow(ctx, `WITH expired AS (
			DELETE FROM bot_shop_reviews WHERE user_id = $1::uuid AND expires_at <= now()
		)
		INSERT INTO bot_shop_reviews (user_id, product_id, recipient)
		VALUES ($1::uuid, $2::uuid, $3) RETURNING id::text`, customerID, productID, recipient).Scan(&reviewID)
	return reviewID, err
}

// ShopReviewFor reads a review the customer was shown. A review is never
// changed after it is written, so an older screen still acts on exactly what
// it displayed.
func (store *PostgresStore) ShopReviewFor(ctx context.Context, customerID, reviewID string) (ShopReview, error) {
	var parsed pgtype.UUID
	if parsed.Scan(reviewID) != nil {
		// Callback data that is not a UUID names no review.
		return ShopReview{}, ErrShopReviewGone
	}
	review := ShopReview{ID: reviewID}
	err := store.pool.QueryRow(ctx, `SELECT product_id::text, recipient FROM bot_shop_reviews
		WHERE id = $2::uuid AND user_id = $1::uuid AND expires_at > now()`, customerID, reviewID).
		Scan(&review.ProductID, &review.Recipient)
	if errors.Is(err, pgx.ErrNoRows) {
		return ShopReview{}, ErrShopReviewGone
	}
	return review, err
}
