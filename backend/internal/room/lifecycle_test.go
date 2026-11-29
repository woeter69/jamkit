package room

import (
	"context"
	"errors"
	"testing"
	"time"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
)

type fakeTimer struct {
	delay time.Duration
	fire  chan time.Time
}

func newTestRoom(t *testing.T) (context.Context, *Room, chan fakeTimer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	timers := make(chan fakeTimer, 16)
	r, err := New(ctx, "room", "alice", Config{OutboundCapacity: 64, Now: func() time.Time { return time.Unix(100, 0) }, After: func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		timers <- fakeTimer{d, ch}
		return ch
	}})
	if err != nil {
		t.Fatal(err)
	}
	return ctx, r, timers
}
func waitKind(t *testing.T, ctx context.Context, events <-chan Event, kind EventKind) Event {
	t.Helper()
	for {
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatal("event stream closed")
			}
			if e.Kind == kind {
				return e
			}
		case <-ctx.Done():
			t.Fatalf("waiting for event %v: %v", kind, ctx.Err())
		}
	}
}
func TestTakeoverFencesCommandsAndOldCleanup(t *testing.T) {
	ctx, r, _ := newTestRoom(t)
	old, oldEvents, first, err := r.Attach(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	current, _, snap, err := r.Attach(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != first.Version || len(snap.Participants) != 1 {
		t.Fatalf("takeover mutated membership: %+v", snap)
	}
	for range oldEvents {
	}
	if err := old.Leave(ctx); !errors.Is(err, ErrReplaced) {
		t.Fatalf("stale cleanup: %v", err)
	}
	if _, err := old.Start(ctx, "tone", "old", snap.Version); !errors.Is(err, ErrReplaced) {
		t.Fatalf("stale command: %v", err)
	}
	if _, err := current.Start(ctx, "tone", "current", snap.Version); err != nil {
		t.Fatal(err)
	}
}
func TestPauseSeekResumeAndCanceledTimers(t *testing.T) {
	ctx, r, timers := newTestRoom(t)
	_, s, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Start(ctx, "alice", "tone", "play", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	readiness := <-timers
	original := s.Playback.Generation
	s, err = r.Ready(ctx, "alice", original)
	if err != nil {
		t.Fatal(err)
	}
	start := <-timers
	if s.Playback.Generation != original {
		t.Fatal("scheduling changed preparation generation")
	}
	s, err = r.Pause(ctx, "alice", "pause", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	start.fire <- time.Unix(200, 0)
	readiness.fire <- time.Unix(200, 0)
	if s.Playback.Status != playback.Paused || !s.Playback.ScheduledStartTime.IsZero() {
		t.Fatalf("pause: %+v", s.Playback)
	}
	s, err = r.Seek(ctx, "alice", "seek", s.Version, 12*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Paused || s.Playback.Position != 12*time.Second {
		t.Fatalf("paused seek: %+v", s.Playback)
	}
	s, err = r.Start(ctx, "alice", "", "resume", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	<-timers
	if s.Playback.Position != 12*time.Second || s.Playback.Status != playback.Preparing {
		t.Fatalf("resume: %+v", s.Playback)
	}
	if _, err = r.Ready(ctx, "alice", original); !errors.Is(err, ErrStale) {
		t.Fatalf("old readiness accepted: %v", err)
	}
	s, err = r.Ready(ctx, "alice", s.Playback.Generation)
	if err != nil {
		t.Fatal(err)
	}
	<-timers
	if s.Playback.Status != playback.Scheduled || s.Playback.Position != 12*time.Second {
		t.Fatalf("new schedule: %+v", s.Playback)
	}
	s, err = r.Seek(ctx, "alice", "seek-running", s.Version, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Preparing || s.Playback.Position != 20*time.Second {
		t.Fatalf("playing seek: %+v", s.Playback)
	}
}
func TestReadinessDeadlineRequiresReadyParticipant(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(map[bool]string{false: "none", true: "partial"}[partial], func(t *testing.T) {
			ctx, r, timers := newTestRoom(t)
			events, _, err := r.Join(ctx, "alice")
			if err != nil {
				t.Fatal(err)
			}
			_, s, err := r.Join(ctx, "bob")
			if err != nil {
				t.Fatal(err)
			}
			s, err = r.Start(ctx, "alice", "tone", "start", s.Version)
			if err != nil {
				t.Fatal(err)
			}
			timer := <-timers
			if partial {
				if _, err = r.Ready(ctx, "alice", s.Playback.Generation); err != nil {
					t.Fatal(err)
				}
			}
			timer.fire <- time.Unix(100, 0)
			if partial {
				waitKind(t, ctx, events, Scheduled)
			} else {
				e := waitKind(t, ctx, events, PlaybackUpdated)
				if e.Playback.Status != playback.Paused || e.Playback.PreparationFailure == "" {
					t.Fatal(e.Playback)
				}
			}
		})
	}
}
func TestLateJoinDoesNotExtendReadinessAndQueuePreservesGeneration(t *testing.T) {
	ctx, r, _ := newTestRoom(t)
	_, s, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.Start(ctx, "alice", "tone", "start", s.Version)
	if err != nil {
		t.Fatal(err)
	}
	gen := s.Playback.Generation
	_, s, err = r.Join(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.MutateQueue(ctx, "bob", "add", s.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "q", Provider: "demo", TrackID: "tone"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Generation != gen {
		t.Fatal("queue changed playback generation")
	}
	s, err = r.Ready(ctx, "alice", gen)
	if err != nil {
		t.Fatal(err)
	}
	if s.Playback.Status != playback.Scheduled {
		t.Fatalf("late join held room: %+v", s.Playback)
	}
}
func TestRequestIDsScopedByParticipantAndDeduplicatedBeforeVersion(t *testing.T) {
	ctx, r, _ := newTestRoom(t)
	_, _, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	_, s, err := r.Join(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	old := s.Version
	s, err = r.MutateQueue(ctx, "alice", "request", old, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "a", Provider: "demo", TrackID: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.MutateQueue(ctx, "alice", "request", old, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "a", Provider: "demo", TrackID: "a"}}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("retry with original version: %v", err)
	}
	if _, err := r.MutateQueue(ctx, "bob", "request", s.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "b", Provider: "demo", TrackID: "b"}}); err != nil {
		t.Fatalf("different user's request ID: %v", err)
	}
}
func TestRoomAdministrationAndTerminalResult(t *testing.T) {
	ctx, r, _ := newTestRoom(t)
	alice, _, _, err := r.Attach(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, _, s, err := r.Attach(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bob.Control(ctx, "permissions", "deny", s.Version, 0, "", true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guest changed mode: %v", err)
	}
	s, err = alice.Control(ctx, "permissions", "mode", s.Version, 0, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !s.CollaborativePlayback {
		t.Fatal("permission change absent")
	}
	s, err = alice.Control(ctx, "transfer", "transfer", s.Version, 0, "bob", false)
	if err != nil {
		t.Fatal(err)
	}
	if s.HostID != "bob" {
		t.Fatal(s.HostID)
	}
	s, err = bob.Control(ctx, "remove", "remove", s.Version, 0, "alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Participants) != 1 {
		t.Fatal(s.Participants)
	}
	if _, err = alice.Start(ctx, "tone", "removed", s.Version); !errors.Is(err, ErrReplaced) {
		t.Fatalf("removed connection: %v", err)
	}
	if _, err = bob.Control(ctx, "end", "end", s.Version, 0, "", false); err != nil {
		t.Fatalf("end result lost to Done: %v", err)
	}
	select {
	case <-r.Done():
	case <-ctx.Done():
		t.Fatal("room did not close")
	}
	if _, err = r.State(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
