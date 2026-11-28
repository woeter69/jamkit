package queue

import (
	"errors"
	"testing"
)

func TestOrderingVotesAndSnapshotIsolation(t *testing.T) {
	q := New(2)
	for _, id := range []string{"a", "b"} {
		if err := q.Apply("alice", Mutation{Action: Add, Item: Item{ID: id, Provider: "demo", TrackID: id}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Apply("alice", Mutation{Action: Add, Item: Item{ID: "c", Provider: "demo", TrackID: "c"}}); !errors.Is(err, ErrFull) {
		t.Fatalf("capacity: %v", err)
	}
	if err := q.Apply("bob", Mutation{Action: Vote, ItemID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Apply("bob", Mutation{Action: Vote, ItemID: "a"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate vote: %v", err)
	}
	if err := q.Apply("alice", Mutation{Action: Move, ItemID: "b", Position: 0}); err != nil {
		t.Fatal(err)
	}
	snapshot := q.Snapshot()
	if snapshot[0].ID != "b" || snapshot[1].ID != "a" || snapshot[1].Votes != 1 {
		t.Fatalf("queue: %+v", snapshot)
	}
	snapshot[0].ID = "changed"
	if item, _ := q.Find("b"); item.ID != "b" {
		t.Fatal("snapshot mutated queue")
	}
	if err := q.Apply("alice", Mutation{Action: Remove, ItemID: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, found := q.Find("a"); found {
		t.Fatal("removed item retained")
	}
}
