package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	if _, err := queries.UpsertPreferences(ctx, db.UpsertPreferencesParams{UserID: id, Settings: []byte(`{"theme":"dark"}`)}); err != nil {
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
}
