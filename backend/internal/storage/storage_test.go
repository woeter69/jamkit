package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"appljamkit/backend/internal/storage/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestCommittedUserAndPreferences(t *testing.T) {
	databaseURL := os.Getenv("JAMKIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("JAMKIT_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	schema := "jamkit_test_" + hex.EncodeToString(suffix[:])
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	if _, err := conn.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../migrations/000001_initial.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	revisions, err := os.ReadFile("../../migrations/000002_durable_revisions.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	migration = append(migration, revisions...)
	if _, err := conn.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		t.Fatal(err)
	}
	id := pgtype.UUID{Bytes: idBytes, Valid: true}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	queries := db.New(tx)
	created, err := queries.CreateUser(ctx, db.CreateUserParams{ID: id, IdentitySubject: "subject-test"})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := queries.EnsurePreferences(ctx, id); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := queries.UpdatePreferences(ctx, db.UpdatePreferencesParams{UserID: id, Settings: []byte(`{"theme":"dark"}`), Revision: 1}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	reader, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close(context.Background())
	if _, err := reader.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.New(reader).GetUserBySubject(ctx, "subject-test")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ID != created.ID || loaded.IdentitySubject != "subject-test" {
		t.Fatalf("committed user: %+v", loaded)
	}
	readTheme := func() string {
		t.Helper()
		var raw []byte
		if err := reader.QueryRow(ctx, "SELECT settings FROM preferences WHERE user_id=$1", id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var settings map[string]string
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		return settings["theme"]
	}
	if theme := readTheme(); theme != "dark" {
		t.Fatalf("committed preferences: %s", theme)
	}
	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.New(tx).UpdatePreferences(ctx, db.UpdatePreferencesParams{UserID: id, Settings: []byte(`{"theme":"light"}`), Revision: 2}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if theme := readTheme(); theme != "dark" {
		t.Fatalf("rollback changed committed preferences: %s", theme)
	}
	rollback, err := os.ReadFile("../../migrations/000001_initial.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	revertRevisions, err := os.ReadFile("../../migrations/000002_durable_revisions.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	rollback = append(revertRevisions, rollback...)
	if _, err := conn.Exec(ctx, string(rollback)); err != nil {
		t.Fatalf("down migration: %v", err)
	}
	if _, err := conn.Exec(ctx, string(migration)); err != nil {
		t.Fatalf("reapply migration: %v", err)
	}
	if _, err := conn.Exec(ctx, string(rollback)); err != nil {
		t.Fatalf("second down migration: %v", err)
	}
}
