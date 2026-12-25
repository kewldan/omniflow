//go:build integration

package integrationtest

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/omniflow/omniflow/internal/backup"
	"github.com/omniflow/omniflow/internal/panelpg"
)

// postgresTool writes a script that runs one PostgreSQL client tool inside the
// harness's own container, so its version always matches the server's.
func (harness *harness) postgresTool(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	script := fmt.Sprintf("#!/bin/sh\nDOCKER_HOST='%s' HOME='%s' exec docker exec -i -e PGUSER -e PGPASSWORD -e PGDATABASE -e PGSSLMODE %s %s \"$@\"\n",
		os.Getenv("DOCKER_HOST"), os.Getenv("HOME"), harness.container, name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// A restore asked for in the panel really replaces the database, and what the
// restored database says about backups is true: the backup it came from is
// completed, the restore is on record, nothing is left running, and the next
// backup is not held back by the one that was in progress inside the dump.
func TestARestoreReplacesTheDatabaseAndLeavesBackupsUsable(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	service := backup.New(harness.pool, slog.New(slog.DiscardHandler), backup.Config{
		Enabled: true, Directory: t.TempDir(), EncryptionKey: bytes.Repeat([]byte{7}, 32), DatabaseURL: harness.url,
		PgDumpPath: harness.postgresTool(t, "pg_dump"), PgRestorePath: harness.postgresTool(t, "pg_restore"),
	})
	kept := harness.customer(ctx, t)
	record, err := service.Create(ctx, "manual", "panel:test")
	if err != nil {
		t.Fatalf("back up: %v", err)
	}
	lost := harness.customer(ctx, t)
	actor := harness.operator(ctx, t, "restore@example.test")
	panel, err := panelpg.New(harness.pool, operationsKey, panelpg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = panel.RequestBackupAction(ctx, panelpg.BackupRequestInput{Action: "restore", BackupID: uuidText(record.ID), Reason: "bad import"}, actor); err != nil {
		t.Fatalf("request: %v", err)
	}
	if done, processErr := service.ProcessRequest(ctx); !done || processErr != nil {
		t.Fatalf("restore: %v, %v", done, processErr)
	}

	var keptRows, lostRows, open, restores int
	var status string
	if err = harness.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM users WHERE id = $1::uuid), (SELECT count(*) FROM users WHERE id = $2::uuid),
		(SELECT count(*) FROM backups WHERE status = 'running')
		  + (SELECT count(*) FROM backup_requests WHERE status IN ('pending', 'running')),
		(SELECT count(*) FROM backup_restores WHERE backup_id = $3 AND status = 'completed' AND reason = 'bad import'),
		(SELECT status FROM backups WHERE id = $3)`, kept, lost, record.ID).Scan(&keptRows, &lostRows, &open, &restores, &status); err != nil {
		t.Fatalf("read the restored database: %v", err)
	}
	if keptRows != 1 || lostRows != 0 {
		t.Fatalf("customers after the restore: %d from the backup, %d from after it", keptRows, lostRows)
	}
	if open != 0 || restores != 1 || status != "completed" {
		t.Fatalf("open = %d, restores = %d, backup = %s", open, restores, status)
	}
	if _, err = service.Create(ctx, "scheduled", ""); err != nil {
		t.Fatalf("the next backup: %v", err)
	}
}
