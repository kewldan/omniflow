package commercepg

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/database/dbgen"
)

// policyTTL is how long the limits shown to customers may lag behind the
// panel. Orders do not use the cached copy: they read the row themselves.
const policyTTL = 5 * time.Second

// policyCache keeps the last limits read for the surfaces that draw them.
type policyCache struct {
	mu            sync.Mutex
	readAt        time.Time
	subscriptions commerce.SubscriptionPolicy
	topUp         commerce.TopUpLimits
}

// policies reads the limits an order is held to. The panel's row is
// authoritative once it exists; until then the environment's values apply,
// which are the ones the row is seeded from.
func (store *Store) policies(ctx context.Context, queries *dbgen.Queries) (commerce.SubscriptionPolicy, commerce.TopUpLimits, error) {
	row, err := queries.GetCommerceSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.options.Subscriptions, store.options.TopUp, nil
	}
	if err != nil {
		return commerce.SubscriptionPolicy{}, commerce.TopUpLimits{}, err
	}
	return commerce.SubscriptionPolicy{
		MultiEnabled: row.MultiSubscriptionEnabled, MaxPerCustomer: int(row.MaxSubscriptionsPerCustomer),
	}, commerce.TopUpLimits{
		Enabled: row.TopupEnabled, Presets: row.TopupPresetsMinor,
		MinimumMinor: row.TopupMinimumMinor, MaximumMinor: row.TopupMaximumMinor,
		WindowLimitMinor: row.TopupWindowLimitMinor, Window: time.Duration(row.TopupWindowSeconds) * time.Second,
	}, nil
}

// shownPolicies is policies for display, cached for policyTTL. A failed read
// keeps the last known limits rather than failing a screen; the order itself
// is still checked against the row.
func (store *Store) shownPolicies() (commerce.SubscriptionPolicy, commerce.TopUpLimits) {
	cache := &store.shown
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.readAt.IsZero() && time.Since(cache.readAt) < policyTTL {
		return cache.subscriptions, cache.topUp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	subscriptions, topUp, err := store.policies(ctx, dbgen.New(store.pool))
	if err != nil {
		store.options.Logger.Warn("commerce limits could not be read", "error", err)
		if cache.readAt.IsZero() {
			subscriptions, topUp = store.options.Subscriptions, store.options.TopUp
		} else {
			subscriptions, topUp = cache.subscriptions, cache.topUp
		}
	}
	cache.readAt, cache.subscriptions, cache.topUp = time.Now(), subscriptions, topUp
	return subscriptions, topUp
}

// SubscriptionPolicy reports the concurrency policy this store enforces.
func (store *Store) SubscriptionPolicy() commerce.SubscriptionPolicy {
	subscriptions, _ := store.shownPolicies()
	return subscriptions
}

// TopUpLimits reports the wallet top-up policy this store enforces.
func (store *Store) TopUpLimits() commerce.TopUpLimits {
	_, topUp := store.shownPolicies()
	return topUp
}
