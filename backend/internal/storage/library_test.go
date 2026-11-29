package storage

import (
	"context"
	"errors"
	"sync"
	"testing"

	"appljamkit/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgtype"
)

func libraryStore(t *testing.T) (context.Context, *Store, string) {
	t.Helper()
	ctx, url := testdb.Open(t)
	store, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return ctx, store, url
}
func idForTest(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func TestConcurrentEnrollmentAndPreferences(t *testing.T) {
	ctx, store, url := libraryStore(t)
	type result struct {
		account Account
		err     error
	}
	results := make(chan result, 16)
	for i := 0; i < 16; i++ {
		go func() { account, err := store.GetAccount(ctx, "alice"); results <- result{account, err} }()
	}
	var first Account
	for i := 0; i < 16; i++ {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if i == 0 {
			first = r.account
		}
		if r.account.ID != first.ID || r.account.Theme != "system" || r.account.PreferencesRevision != 1 {
			t.Fatalf("enrollment: %+v", r.account)
		}
	}
	for i := 0; i < 16; i++ {
		go func(i int) {
			theme := "light"
			if i%2 == 0 {
				theme = "dark"
			}
			account, err := store.UpdatePreferences(ctx, "alice", theme, 1)
			results <- result{account, err}
		}(i)
	}
	successes, conflicts := 0, 0
	for i := 0; i < 16; i++ {
		r := <-results
		if errors.Is(r.err, ErrConflict) {
			conflicts++
			continue
		}
		if r.err != nil {
			t.Fatal(r.err)
		}
		successes++
		if r.account.PreferencesRevision != 2 {
			t.Fatal(r.account)
		}
	}
	if successes != 1 || conflicts != 15 {
		t.Fatalf("lost update protection: success=%d conflict=%d", successes, conflicts)
	}
	store.Close()
	reopened, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	account, err := reopened.GetAccount(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if account.ID != first.ID || account.PreferencesRevision != 2 || account.Theme == "system" {
		t.Fatalf("restart lost account/preferences: %+v", account)
	}
}
func TestSavedRoomOwnershipRevisionAndRestart(t *testing.T) {
	ctx, store, url := libraryStore(t)
	id := idForTest(t)
	saved, err := store.SaveRoom(ctx, "alice", id, "Friday", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	retried, err := store.SaveRoom(ctx, "alice", id, "Friday", true, 0)
	if err != nil || retried != saved {
		t.Fatalf("create retry: %+v %v", retried, err)
	}
	saved, err = store.SaveRoom(ctx, "alice", id, "Saturday", false, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 2 {
		t.Fatal(saved)
	}
	if _, err := store.SaveRoom(ctx, "alice", id, "stale", true, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err := store.SaveRoom(ctx, "alice", id, "conflicting create", false, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting create: %v", err)
	}
	if _, err := store.GetSavedRoom(ctx, "bob", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner fetch: %v", err)
	}
	for _, expected := range []int64{0, 2} {
		if _, err := store.SaveRoom(ctx, "bob", id, "stolen", true, expected); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cross-owner write: %v", err)
		}
	}
	if err := store.DeleteSavedRoom(ctx, "bob", id, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner delete: %v", err)
	}
	other, err := store.ListSavedRooms(ctx, "bob")
	if err != nil || len(other) != 0 {
		t.Fatalf("cross-owner list: %v %v", other, err)
	}
	store.Close()
	reopened, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	fetched, err := reopened.GetSavedRoom(ctx, "alice", id)
	if err != nil || fetched != saved {
		t.Fatalf("definition restart: %+v %v", fetched, err)
	}
	if err := reopened.DeleteSavedRoom(ctx, "alice", id, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := reopened.DeleteSavedRoom(ctx, "alice", id, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetSavedRoom(ctx, "alice", id); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
func TestSavedRoomQuotaIsAtomicAcrossDevices(t *testing.T) {
	ctx, store, _ := libraryStore(t)
	var first SavedRoom
	for i := 0; i < MaxSavedRooms-1; i++ {
		saved, err := store.SaveRoom(ctx, "alice", idForTest(t), "Room", false, 0)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = saved
		}
	}
	ids := []pgtype.UUID{idForTest(t), idForTest(t)}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range ids {
		wg.Add(1)
		go func(id pgtype.UUID) {
			defer wg.Done()
			_, err := store.SaveRoom(ctx, "alice", id, "Last", false, 0)
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	success, limited := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrLimit) {
			limited++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || limited != 1 {
		t.Fatalf("quota race: success=%d limited=%d", success, limited)
	}
	rooms, err := store.ListSavedRooms(ctx, "alice")
	if err != nil || len(rooms) != MaxSavedRooms {
		t.Fatalf("quota list: %d %v", len(rooms), err)
	}
	if _, err := store.SaveRoom(ctx, "alice", first.ID, first.Name, false, 0); err != nil {
		t.Fatalf("idempotent retry at quota: %v", err)
	}
}
func TestInvalidDurableInputsAndCanceledMutation(t *testing.T) {
	ctx, store, _ := libraryStore(t)
	if _, err := store.UpdatePreferences(ctx, "alice", "unknown", 1); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := store.SaveRoom(ctx, "alice", idForTest(t), "   ", false, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.GetAccount(canceled, "canceled"); err == nil {
		t.Fatal("canceled mutation committed")
	}
	account, err := store.GetAccount(ctx, "canceled")
	if err != nil || account.PreferencesRevision != 1 {
		t.Fatalf("canceled enrollment recovery: %+v %v", account, err)
	}
}
