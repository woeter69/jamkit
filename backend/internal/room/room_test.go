package room

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/syncengine"
)

func TestPermissionsStaleDuplicateAndSlowConsumer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, "r", "host", Config{OutboundCapacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	hostEvents, s, err := r.Join(ctx, "host")
	if err != nil {
		t.Fatal(err)
	}
	_, s, err = r.Join(ctx, "guest")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Start(ctx, "guest", "tone", "x", s.Version); !errors.Is(err, ErrForbidden) {
		t.Fatalf("permission: %v", err)
	}
	if _, err = r.Start(ctx, "host", "tone", "x", s.Version-1); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	<-hostEvents
	<-hostEvents
	s, err = r.Start(ctx, "host", "tone", "x", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Start(ctx, "host", "tone", "x", s.Version); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
	// Guest does not read and is evicted on the next broadcast. Host keeps up.
	s, err = r.Start(ctx, "host", "tone-2", "y", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Participants) != 1 || s.Participants[0] != "host" {
		t.Fatalf("slow subscriber not isolated: %v", s.Participants)
	}
	if _, err = r.Start(ctx, "guest", "tone-3", "z", s.Version); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disconnected guest: %v", err)
	}
	cancel()
	select {
	case <-r.Done():
	case <-time.After(time.Second):
		t.Fatal("room did not stop")
	}
}

func TestHostMigrationAndReadinessDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixed := time.Unix(100, 0)
	r, err := New(ctx, "r", "host", Config{ReadinessTimeout: 10 * time.Millisecond, Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	_, s, err := r.Join(ctx, "host")
	if err != nil {
		t.Fatal(err)
	}
	_, s, err = r.Join(ctx, "guest")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Start(ctx, "host", "tone", "request", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	prepareGeneration := s.Playback.Version
	if err := r.Leave(ctx, "host"); err != nil {
		t.Fatal(err)
	}
	s, err = r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.HostID != "guest" {
		t.Fatalf("host after migration: %s", s.HostID)
	}
	if _, err = r.Ready(ctx, "guest", prepareGeneration); err != nil {
		t.Fatalf("readiness after presence change: %v", err)
	}
	s, err = r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Scheduled {
		t.Fatalf("status after ready: %v", s.Playback.Status)
	}
	_, err = r.Start(ctx, "guest", "tone-2", "request-2", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Second)
	for {
		s, err = r.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s.Playback.Status == playback.Scheduled {
			break
		}
		select {
		case <-deadline:
			t.Fatal("readiness deadline did not schedule")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if !s.Playback.ScheduledStartTime.Equal(fixed.Add(500 * time.Millisecond)) {
		t.Fatal(s.Playback.ScheduledStartTime)
	}
}

func TestQueuePermissionsOrderingAndVotes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, "room", "alice", Config{})
	if err != nil {
		t.Fatal(err)
	}
	_, s, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	_, s, err = r.Join(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.MutateQueue(ctx, "alice", "add-a", s.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "a", Provider: "demo", TrackID: "tone-a"}})
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.MutateQueue(ctx, "bob", "add-b", s.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "b", Provider: "demo", TrackID: "tone-b"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.MutateQueue(ctx, "bob", "move", s.Version, queue.Mutation{Action: queue.Move, ItemID: "b", Position: 0}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guest move: %v", err)
	}
	if _, err = r.MutateQueue(ctx, "bob", "remove", s.Version, queue.Mutation{Action: queue.Remove, ItemID: "a"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guest remove: %v", err)
	}
	s, err = r.MutateQueue(ctx, "alice", "move", s.Version, queue.Mutation{Action: queue.Move, ItemID: "b", Position: 0})
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.MutateQueue(ctx, "bob", "vote", s.Version, queue.Mutation{Action: queue.Vote, ItemID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.MutateQueue(ctx, "bob", "vote-again", s.Version, queue.Mutation{Action: queue.Vote, ItemID: "a"}); !errors.Is(err, queue.ErrDuplicate) {
		t.Fatalf("repeat vote: %v", err)
	}
	if _, err = r.MutateQueue(ctx, "bob", "vote", s.Version, queue.Mutation{Action: queue.Vote, ItemID: "b"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("request replay: %v", err)
	}
	if len(s.Queue) != 2 || s.Queue[0].ID != "b" || s.Queue[1].ID != "a" || s.Queue[1].Votes != 1 {
		t.Fatalf("queue snapshot: %+v", s.Queue)
	}
	if _, err = r.MutateQueue(ctx, "alice", "old", s.Version-1, queue.Mutation{Action: queue.Remove, ItemID: "a"}); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
}

func TestCollaborativePlaybackAllowsGuest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, "room", "alice", Config{CollaborativePlayback: true})
	if err != nil {
		t.Fatal(err)
	}
	_, s, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	_, s, err = r.Join(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Start(ctx, "bob", "tone", "guest-start", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Preparing {
		t.Fatalf("status: %v", s.Playback.Status)
	}
}

func TestScheduledPlaybackTransitionsToPlaying(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixed := time.Unix(100, 0)
	var nowNanos atomic.Int64
	nowNanos.Store(fixed.UnixNano())
	fire := make(chan time.Time, 1)
	r, err := New(ctx, "room", "alice", Config{Now: func() time.Time { return time.Unix(0, nowNanos.Load()) }, After: func(time.Duration) <-chan time.Time { return fire }})
	if err != nil {
		t.Fatal(err)
	}
	events, s, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Start(ctx, "alice", "tone", "play", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Ready(ctx, "alice", s.Playback.Version)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Scheduled {
		t.Fatal(s.Playback.Status)
	}
	start := s.Playback.ScheduledStartTime
	nowNanos.Store(start.Add(2 * time.Second).UnixNano())
	fire <- start
	deadline := time.After(time.Second)
	for {
		s, err = r.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s.Playback.Status == playback.Playing {
			break
		}
		select {
		case <-deadline:
			t.Fatal("playing transition absent")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if !s.Playback.ReferenceServerTime.Equal(start) || s.Playback.ExpectedPosition(start.Add(2*time.Second)) != 2*time.Second {
		t.Fatalf("timeline: %+v", s.Playback)
	}
	found := false
	for len(events) > 0 {
		if event := <-events; event.Kind == PlaybackUpdated && event.Playback.Status == playback.Playing {
			found = true
		}
	}
	if !found {
		t.Fatal("playing event absent")
	}
	assessment, err := r.ReportDrift(ctx, "alice", s.Playback.Version, 2600, 0, true)
	if err != nil || assessment.Action != syncengine.SuggestSeek || assessment.ExpectedPosition != 2*time.Second {
		t.Fatalf("drift assessment: %+v %v", assessment, err)
	}
	assessment, err = r.ReportDrift(ctx, "alice", s.Playback.Version, 2600, 0, true)
	if err != nil || assessment.Action != syncengine.Observe {
		t.Fatalf("drift cooldown: %+v %v", assessment, err)
	}
	if _, err = r.ReportDrift(ctx, "alice", s.Playback.Version-1, 2600, 0, true); !errors.Is(err, ErrStale) {
		t.Fatalf("stale drift: %v", err)
	}
	if _, err = r.ReportDrift(ctx, "alice", s.Playback.Version, -1, 0, true); !errors.Is(err, ErrInvalidDrift) {
		t.Fatalf("invalid drift: %v", err)
	}
}

func TestIdleRoomExpiration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, "empty", "host", Config{IdleTimeout: 15 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.Done():
	case <-time.After(time.Second):
		t.Fatal("empty room did not expire")
	}
	if _, err := r.State(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("expired room state: %v", err)
	}
	r, err = New(ctx, "occupied", "host", Config{IdleTimeout: 15 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, snapshot, err := r.Join(ctx, "host")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.LastActivity.IsZero() {
		t.Fatal("missing last activity")
	}
	time.Sleep(30 * time.Millisecond)
	if _, err := r.State(ctx); err != nil {
		t.Fatalf("occupied room expired: %v", err)
	}
	if err := r.Leave(ctx, "host"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.Done():
	case <-time.After(time.Second):
		t.Fatal("vacant room did not expire")
	}
}
