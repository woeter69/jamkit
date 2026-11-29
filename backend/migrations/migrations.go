// Package migrations applies the checked-in SQL in a transaction. Active room
// state is never persisted by these migrations.
package migrations

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed 000001_initial.up.sql
var initial string

//go:embed 000002_durable_revisions.up.sql
var durableRevisions string

var steps = []string{initial, durableRevisions}

const Version = 2
const lockKey int64 = 0x4a414d4b4954

type Beginner interface {
	Begin(context.Context) (pgx.Tx, error)
}
type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func checksum(sql string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(sql))) }

// Apply serializes concurrent migration commands with a transaction-scoped
// PostgreSQL advisory lock. Schema creation and the version marker commit together.
func Apply(ctx context.Context, database Beginner) error {
	tx, err := database.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return fmt.Errorf("lock migration: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS app_schema_migrations (
 version integer PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create migration registry: %w", err)
	}
	var current, count int
	if err := tx.QueryRow(ctx, "SELECT COALESCE(MAX(version),0), count(*) FROM app_schema_migrations").Scan(&current, &count); err != nil {
		return fmt.Errorf("read migration version: %w", err)
	}
	if current < 0 || count != current {
		return errors.New("migration registry has missing or unexpected versions")
	}
	if current > Version {
		return fmt.Errorf("database version %d is newer than supported version %d", current, Version)
	}
	// Validate every already applied step, including earlier checksums, before
	// applying any new SQL. Never silently adopt a modified old migration.
	for version := 1; version <= current; version++ {
		var recorded string
		if err := tx.QueryRow(ctx, "SELECT checksum FROM app_schema_migrations WHERE version=$1", version).Scan(&recorded); err != nil {
			return fmt.Errorf("missing migration %d: %w", version, err)
		}
		if recorded != checksum(steps[version-1]) {
			return fmt.Errorf("migration %d checksum mismatch", version)
		}
	}
	for version := current + 1; version <= Version; version++ {
		if _, err := tx.Exec(ctx, steps[version-1]); err != nil {
			return fmt.Errorf("apply migration %d: %w", version, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO app_schema_migrations(version,checksum) VALUES ($1,$2)", version, checksum(steps[version-1])); err != nil {
			return fmt.Errorf("record migration %d: %w", version, err)
		}
	}
	if err := Check(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// Check refuses an absent, modified, or unsupported schema. The server checks
// readiness with this function; operators apply migrations explicitly.
func Check(ctx context.Context, database Querier) error {
	var current int
	var recorded string
	err := database.QueryRow(ctx, "SELECT version,checksum FROM app_schema_migrations ORDER BY version DESC LIMIT 1").Scan(&current, &recorded)
	if err != nil {
		return fmt.Errorf("schema not ready; run cmd/migrate: %w", err)
	}
	if current != Version {
		return fmt.Errorf("database version %d does not match supported version %d", current, Version)
	}
	var count int
	if err := database.QueryRow(ctx, "SELECT count(*) FROM app_schema_migrations").Scan(&count); err != nil {
		return fmt.Errorf("read migration registry: %w", err)
	}
	if count != Version {
		return errors.New("migration registry has missing or unexpected versions")
	}
	for version, sql := range steps {
		if err := database.QueryRow(ctx, "SELECT checksum FROM app_schema_migrations WHERE version=$1", version+1).Scan(&recorded); err != nil {
			return fmt.Errorf("missing migration %d: %w", version+1, err)
		}
		if recorded != checksum(sql) {
			return errors.New("migration checksum mismatch; restore the original migration before proceeding")
		}
	}
	return nil
}
