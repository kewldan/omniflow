package commercepg

import (
	"context"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// execer is a pool, a connection, or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// ReleaseUnpaidOffers gives back the personal offers that orders closed
// without payment had taken: active again while their time lasts, expired
// after it. An offer is spent by a paid order, not by an attempt. An empty
// customerID covers everybody.
func ReleaseUnpaidOffers(ctx context.Context, db execer, customerID string) (int64, error) {
	tag, err := db.Exec(ctx, `
		WITH freed AS (
			SELECT o.id, o.expires_at > now()
				AND row_number() OVER (PARTITION BY o.user_id, o.promotion_id ORDER BY o.expires_at DESC, o.id) = 1
				AND NOT EXISTS (SELECT 1 FROM personal_offers other
					WHERE other.user_id = o.user_id AND other.promotion_id = o.promotion_id AND other.status = 'active') AS live
			FROM personal_offers o JOIN orders ord ON ord.id = o.order_id
			WHERE o.status = 'redeemed' AND ord.state IN ('cancelled', 'expired')
			  AND ($1 = '' OR o.user_id = NULLIF($1, '')::uuid)
		)
		UPDATE personal_offers o
		SET status = CASE WHEN freed.live THEN 'active' ELSE 'expired' END, order_id = NULL,
			resolved_at = CASE WHEN freed.live THEN NULL ELSE now() END
		FROM freed WHERE freed.id = o.id`, customerID)
	return tag.RowsAffected(), err
}

// respendOffer marks the offer behind a closed order as used again when the
// money for that order arrives after all.
func respendOffer(ctx context.Context, db execer, orderID pgtype.UUID) error {
	_, err := db.Exec(ctx, `
		UPDATE personal_offers SET status = 'redeemed', order_id = $1, resolved_at = now()
		WHERE id = (SELECT o.id FROM promo_redemptions r
			JOIN personal_offers o ON o.user_id = r.user_id AND o.promotion_id = r.promotion_id
			WHERE r.order_id = $1 AND o.status = 'active' LIMIT 1)`, orderID)
	return err
}
