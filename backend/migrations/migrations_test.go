package migrations_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"appljamkit/backend/migrations"
	"github.com/jackc/pgx/v5"
)

func testDatabase(t *testing.T) (context.Context, *pgx.Conn, string) {
	t.Helper()
	databaseURL := os.Getenv("JAMKIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("JAMKIT_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	schema := pgx.Identifier{"migration_test_" + hex.EncodeToString(random[:])}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE")
		_ = conn.Close(cleanup)
	})
	if _, err := conn.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	return ctx, conn, schema
}
func TestMigrationIdempotenceAndIntegrity(t *testing.T) {
	ctx, conn, _ := testDatabase(t)
	if err := migrations.Check(ctx, conn); err == nil {
		t.Fatal("unmigrated database reported ready")
	}
	for i := 0; i < 2; i++ {
		if err := migrations.Apply(ctx, conn); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Check(ctx, conn); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM app_schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != migrations.Version {
		t.Fatal("duplicate migration registry rows")
	}
	if _, err := conn.Exec(ctx, "UPDATE app_schema_migrations SET checksum='tampered'"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Check(ctx, conn); err == nil {
		t.Fatal("checksum change accepted")
	}
	if err := migrations.Apply(ctx, conn); err == nil {
		t.Fatal("migration reapplied over checksum change")
	}
	if _, err := conn.Exec(ctx, "UPDATE app_schema_migrations SET version=$1 WHERE version=$2", migrations.Version+1, migrations.Version); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, conn); err == nil {
		t.Fatal("downgrade accepted")
	}
}
func TestConcurrentMigrationCommandsSerialize(t *testing.T) {
	ctx, conn, schema := testDatabase(t)
	second, err := pgx.Connect(ctx, os.Getenv("JAMKIT_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close(context.Background())
	if _, err := second.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	go func() { done <- migrations.Apply(ctx, conn) }()
	go func() { done <- migrations.Apply(ctx, second) }()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Check(ctx, conn); err != nil {
		t.Fatal(err)
	}
}
func TestFailedMigrationRollsBackRegistry(t *testing.T) {
	ctx, conn, _ := testDatabase(t)
	if _, err := conn.Exec(ctx, "CREATE TABLE users (id integer)"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, conn); err == nil {
		t.Fatal("conflicting schema migrated")
	}
	var absent bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass('app_schema_migrations') IS NULL").Scan(&absent); err != nil {
		t.Fatal(err)
	}
	if !absent {
		t.Fatal("failed migration left a registry behind")
	}
}

func TestUpgradeFromVersionOneAndHistoricalChecksums(t *testing.T) {
	ctx, conn, _ := testDatabase(t)
	initial, err := os.ReadFile("000001_initial.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(initial)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE app_schema_migrations (version integer PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(initial))
	if _, err := conn.Exec(ctx, "INSERT INTO app_schema_migrations(version,checksum) VALUES(1,$1)", checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO users(id,identity_subject) VALUES ('00000000-0000-4000-8000-000000000001','existing'); INSERT INTO preferences(user_id,settings) VALUES ('00000000-0000-4000-8000-000000000001','{"theme":"dark"}')`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Check(ctx, conn); err == nil {
		t.Fatal("version one reported current")
	}
	if err := migrations.Apply(ctx, conn); err != nil {
		t.Fatal(err)
	}
	var revision int64
	var theme string
	if err := conn.QueryRow(ctx, "SELECT revision,settings->>'theme' FROM preferences").Scan(&revision, &theme); err != nil {
		t.Fatal(err)
	}
	if revision != 1 || theme != "dark" {
		t.Fatalf("upgrade lost preferences: %d %s", revision, theme)
	}
	if _, err := conn.Exec(ctx, "UPDATE app_schema_migrations SET checksum='changed' WHERE version=1"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Check(ctx, conn); err == nil {
		t.Fatal("changed historical checksum passed readiness")
	}
	if err := migrations.Apply(ctx, conn); err == nil {
		t.Fatal("changed historical checksum passed migration")
	}
}
