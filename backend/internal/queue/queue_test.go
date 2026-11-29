package queue

import (
	"errors"
	"fmt"
	"strings"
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

func TestSnapshotBudgetAndVotersRemainBounded(t *testing.T) {
	q := New(128)
	user := strings.Repeat("u", 128)
	count := 0
	for i := 0; i < 128; i++ {
		id := fmt.Sprintf("%064d", i)
		err := q.Apply(user, Mutation{Action: Add, Item: Item{ID: id, Provider: strings.Repeat("p", 32), TrackID: strings.Repeat("t", 256)}})
		if errors.Is(err, ErrFull) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count == 0 || count >= 128 || q.bytes > MaxSnapshotBytes {
		t.Fatalf("snapshot budget not enforced: count=%d bytes=%d", count, q.bytes)
	}
	first := q.Snapshot()[0]
	if err := q.Apply(user, Mutation{Action: Remove, ItemID: first.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.Apply(user, Mutation{Action: Add, Item: Item{ID: "replacement", Provider: "demo", TrackID: "tone"}}); err != nil {
		t.Fatal("removal did not free byte budget", err)
	}
	for i := 0; i < MaxVotersPerItem; i++ {
		if err := q.Apply(fmt.Sprintf("voter-%d", i), Mutation{Action: Vote, ItemID: "replacement"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Apply("overflow-voter", Mutation{Action: Vote, ItemID: "replacement"}); !errors.Is(err, ErrFull) {
		t.Fatal("voter budget not enforced", err)
	}
}

func TestDurationIsBoundedDemoMetadata(t *testing.T) {
	for _, item := range []Item{
		{ID: "a", Provider: "demo", TrackID: "tone", DurationMillis: -1},
		{ID: "a", Provider: "demo", TrackID: "tone", DurationMillis: 24*60*60*1000 + 1},
		{ID: "a", Provider: "apple-music", TrackID: "tone", DurationMillis: 1000},
	} {
		q := New(4)
		if err := q.Apply("alice", Mutation{Action: Add, Item: item}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid duration accepted: %+v %v", item, err)
		}
		if len(q.Snapshot()) != 0 {
			t.Fatal("rejected duration mutated queue")
		}
	}
	q := New(4)
	if err := q.Apply("alice", Mutation{Action: Add, Item: Item{ID: "a", Provider: "demo", TrackID: "tone", DurationMillis: 24 * 60 * 60 * 1000}}); err != nil {
		t.Fatal(err)
	}
	if q.Snapshot()[0].DurationMillis != 24*60*60*1000 {
		t.Fatal("duration not retained")
	}
}
