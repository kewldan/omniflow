//go:build integration

// Package integrationtest exercises the database contract end to end against a
// real PostgreSQL instance started by Testcontainers.
//
// These tests are behind the `integration` build tag so the default `go test
// ./...` stays fast and needs no Docker daemon. CI runs them separately.
package integrationtest

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/app"
	"github.com/omniflow/omniflow/internal/commercepg"
	"github.com/omniflow/omniflow/internal/config"
	"github.com/omniflow/omniflow/internal/jobs"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// harness is one migrated database shared by the tests in a single package run.
type harness struct {
	pool *pgxpool.Pool
	url  string
	// container names the database's container, for a test that runs a
	// PostgreSQL tool of exactly the server's version inside it.
	container string
}

// newHarness starts PostgreSQL, applies every committed migration in filename
// order, and returns a pool. Applying the real migration files — rather than a
// hand-maintained schema dump — is what makes these tests a migration gate as
// well as a repository gate.
func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	container, err := postgres.Run(ctx, "postgres:19.0-alpine",
		postgres.WithDatabase("omniflow"),
		postgres.WithUsername("omniflow"),
		postgres.WithPassword("omniflow"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(90*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start PostgreSQL: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(container) })

	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	applyMigrations(ctx, t, pool)
	return &harness{pool: pool, url: url, container: container.GetContainerID()}
}

func applyMigrations(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	directory := filepath.Join("..", "..", "database", "migrations")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".sql" {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no migrations were found")
	}
	for _, name := range names {
		statements, readErr := os.ReadFile(filepath.Join(directory, name))
		if readErr != nil {
			t.Fatalf("read %s: %v", name, readErr)
		}
		if _, err := pool.Exec(ctx, string(statements)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

// TestMigrationsApplyFromABareDatabase is the migration gate: every
// installation is the empty database plus the committed migrations, so a
// migration that cannot run in order fails here rather than in production.
func TestMigrationsApplyFromABareDatabase(t *testing.T) {
	harness := newHarness(t)
	ctx := context.Background()
	for _, table := range []string{
		"users", "orders", "entitlements", "subscriptions", "wallet_topups", "carts",
		"addons", "addon_versions", "order_addon_lines", "entitlement_addons",
		"operator_topics", "operator_notifications", "backups", "backup_restores",
		"maintenance_state", "maintenance_events", "plan_version_squads",
		"admin_users", "admin_user_roles", "admin_sessions", "admin_recovery_codes",
		"admin_password_resets", "admin_setup_tokens",
		"admin_oidc_providers", "admin_oidc_identities",
	} {
		var exists bool
		if err := harness.pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = $1)`, table).
			Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("table %s is missing after migration", table)
		}
	}
}

// TestRiverSchemaShipsWithTheMigrations is the River upgrade gate: the
// committed migrations must leave River's queue schema at exactly the version
// the linked River expects. A River bump that adds a schema version without a
// matching migration fails here instead of as a worker that cannot start.
func TestRiverSchemaShipsWithTheMigrations(t *testing.T) {
	harness := newHarness(t)
	ctx := context.Background()
	migrator, err := rivermigrate.New(riverpgxv5.New(harness.pool), nil)
	if err != nil {
		t.Fatalf("build River migrator: %v", err)
	}
	result, err := migrator.Validate(ctx, nil)
	if err != nil {
		t.Fatalf("validate River schema: %v", err)
	}
	if !result.OK {
		t.Fatalf("River schema is behind the linked River version: %v", result.Messages)
	}
}

// commerce builds the commerce core the way the api, the bot, and the worker
// do: through app.NewCommerceCore over an insert-only River client, so every
// settlement a test performs inserts its fulfillment job in the paying
// transaction. Building the store by hand with no enqueue hook is the exact
// configuration in which the bot once settled orders and provisioned nothing;
// the constructor now refuses it, and the harness offers no other way in.
func (harness *harness) commerce(t *testing.T, cfg config.CommerceConfig) *app.CommerceCore {
	t.Helper()
	client, err := jobs.NewInsertOnlyClient(harness.pool)
	if err != nil {
		t.Fatalf("build River client: %v", err)
	}
	core, err := app.NewCommerceCore(cfg, harness.pool, client, app.CommerceOptions{
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("build commerce core: %v", err)
	}
	return core
}

// commerceStore is the order store of a production-wired commerce core.
func (harness *harness) commerceStore(t *testing.T, cfg config.CommerceConfig) *commercepg.Store {
	t.Helper()
	return harness.commerce(t, cfg).Store
}
