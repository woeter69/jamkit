package room

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
)

type completionFixture struct {
	ctx     context.Context
	room    *Room
	session *Session
	events  <-chan Event
	timers  chan fakeTimer
	now     atomic.Int64
}

func newCompletionFixture(t *testing.T) *completionFixture {
	t.Helper()
	f := &completionFixture{timers: make(chan fakeTimer, 32)}
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	f.now.Store(int64(100 * time.Second))
	var err error
	f.room, err = New(f.ctx, "completion", "alice", Config{OutboundCapacity: 128, Now: func() time.Time { return time.Unix(0, f.now.Load()) }, After: func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		f.timers <- fakeTimer{d, ch}
		return ch
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.session, f.events, _, err = f.room.Attach(f.ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *completionFixture) state(t *testing.T) Snapshot {
	t.Helper()
	s, err := f.room.State(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func (f *completionFixture) add(t *testing.T, id, provider, track string, duration int64) {
	t.Helper()
	_, err := f.session.MutateQueue(f.ctx, "add-"+id, f.state(t).Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: id, Provider: provider, TrackID: track, DurationMillis: duration}})
	if err != nil {
		t.Fatal(err)
	}
}
func (f *completionFixture) start(t *testing.T, id string, auto bool) Snapshot {
	t.Helper()
	s, err := f.session.SelectQueue(f.ctx, id, "play-"+id, f.state(t).Version, auto)
	if err != nil {
		t.Fatal(err)
	}
	<-f.timers // readiness deadline
	return f.ready(t, s)
}
func (f *completionFixture) ready(t *testing.T, s Snapshot) Snapshot {
	t.Helper()
	s, err := f.session.Ready(f.ctx, s.Playback.Generation)
	if err != nil {
		t.Fatal(err)
	}
	timer := <-f.timers
	f.now.Store(s.Playback.ScheduledStartTime.UnixNano())
	timer.fire <- time.Unix(0, f.now.Load())
	return f.waitStatus(t, playback.Playing)
}
func (f *completionFixture) waitStatus(t *testing.T, status playback.Status) Snapshot {
	t.Helper()
	for {
		s := f.state(t)
		if s.Playback.Status == status {
			return s
		}
		select {
		case <-f.ctx.Done():
			t.Fatalf("waiting for %v: %+v", status, s)
		case <-time.After(time.Millisecond):
		}
	}
}
func (f *completionFixture) finish(t *testing.T, s Snapshot) Snapshot {
	t.Helper()
	timer := <-f.timers
	f.now.Store(s.Playback.ReferenceServerTime.Add(s.Playback.Duration - s.Playback.Position).UnixNano())
	timer.fire <- time.Unix(0, f.now.Load())
	return f.waitStatus(t, playback.Ended)
}
func TestCompletionAdvancesDistinctEntriesAndExhaustsQueue(t *testing.T) {
	f := newCompletionFixture(t)
	// The same catalog track appears twice, with distinct queue identities.
	f.add(t, "first", "demo", "tone", 1000)
	f.add(t, "second", "demo", "tone", 2000)
	s := f.start(t, "first", true)
	firstGen := s.Playback.Generation
	timer := <-f.timers
	f.now.Store(s.Playback.ReferenceServerTime.Add(time.Second).UnixNano())
	timer.fire <- time.Unix(0, f.now.Load())
	next := f.waitStatus(t, playback.Preparing)
	if next.Playback.QueueItemID != "second" || next.Playback.Generation <= firstGen || len(next.Queue) != 1 || next.Playback.Position != 0 || !next.Playback.AutoAdvance {
		t.Fatalf("next track: %+v", next)
	}
	<-f.timers
	s = f.ready(t, next)
	done := f.finish(t, s)
	if done.Playback.Position != 2*time.Second || done.Playback.CompletionReason != "Queue exhausted" || len(done.Queue) != 0 {
		t.Fatalf("completion: %+v", done)
	}
	if done.Playback.ExpectedPosition(time.Unix(1000, 0)) != 2*time.Second {
		t.Fatal("ended position keeps increasing")
	}
	// Ended is a track state; the room remains usable, and replay starts at zero.
	if _, err := f.session.Control(f.ctx, "pause", "pause-ended", done.Version, 0, "", false); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("pause ended: %v", err)
	}
	replay, err := f.session.Start(f.ctx, "", "replay", done.Version)
	if err != nil {
		t.Fatal(err)
	}
	if replay.Playback.Position != 0 || replay.Playback.QueueItemID != "" || replay.Playback.AutoAdvance {
		t.Fatalf("replay resurrected consumed entry: %+v", replay)
	}
}
func TestPauseAndSeekCancelCompletionDeadline(t *testing.T) {
	f := newCompletionFixture(t)
	f.add(t, "one", "demo", "tone", 5000)
	s := f.start(t, "one", false)
	oldEnd := <-f.timers
	f.now.Store(s.Playback.ReferenceServerTime.Add(time.Second).UnixNano())
	paused, err := f.session.Control(f.ctx, "pause", "pause", s.Version, 0, "", false)
	if err != nil {
		t.Fatal(err)
	}
	oldEnd.fire <- time.Unix(0, f.now.Load())
	if got := f.state(t); got.Playback.Status != playback.Paused || got.Playback.Position != time.Second {
		t.Fatalf("old end changed pause: %+v", got)
	}
	sought, err := f.session.Control(f.ctx, "seek", "seek", paused.Version, 20*time.Second, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if sought.Playback.Position != 5*time.Second {
		t.Fatal("seek was not clamped to duration")
	}
	resumed, err := f.session.Start(f.ctx, "", "resume", sought.Version)
	if err != nil {
		t.Fatal(err)
	}
	<-f.timers
	s = f.ready(t, resumed)
	done := f.finish(t, s)
	if done.Playback.Position != 5*time.Second || done.Playback.Generation <= paused.Playback.Generation || len(done.Queue) != 0 {
		t.Fatalf("resumed completion: %+v", done)
	}
}
func TestCompletionDoesNotSkipUnavailableHead(t *testing.T) {
	for _, provider := range []string{"apple-music", "demo"} {
		t.Run(provider, func(t *testing.T) {
			f := newCompletionFixture(t)
			f.add(t, "first", "demo", "tone", 1000)
			f.add(t, "unavailable", provider, "other", 0)
			f.add(t, "last", "demo", "tone", 1000)
			done := f.finish(t, f.start(t, "first", true))
			if done.Playback.CompletionReason == "Track completed" || done.Queue[0].ID != "unavailable" || done.Playback.QueueItemID != "first" {
				t.Fatalf("unavailable track silently skipped: %+v", done)
			}
		})
	}
}
func TestRemovedPlayingEntryCannotBeReusedOrConsumeReplacement(t *testing.T) {
	f := newCompletionFixture(t)
	f.add(t, "one", "demo", "tone", 1000)
	f.add(t, "two", "demo", "other", 1000)
	s := f.start(t, "one", false)
	s, err := f.session.MutateQueue(f.ctx, "remove", s.Version, queue.Mutation{Action: queue.Remove, ItemID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.session.MutateQueue(f.ctx, "reuse", s.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "one", Provider: "demo", TrackID: "replacement", DurationMillis: 1000}}); !errors.Is(err, queue.ErrDuplicate) {
		t.Fatalf("selected ID reused: %v", err)
	}
	done := f.finish(t, s)
	if len(done.Queue) != 1 || done.Queue[0].ID != "two" {
		t.Fatalf("completion consumed a different entry: %+v", done)
	}
}

func TestCompletionRechecksEarlyDeadline(t *testing.T) {
	f := newCompletionFixture(t)
	f.add(t, "one", "demo", "tone", 1000)
	s := f.start(t, "one", false)
	timer := <-f.timers
	f.now.Store(s.Playback.ReferenceServerTime.Add(500 * time.Millisecond).UnixNano())
	timer.fire <- time.Unix(0, f.now.Load())
	rearmed := <-f.timers
	if rearmed.delay != 500*time.Millisecond || f.state(t).Playback.Status != playback.Playing {
		t.Fatal("early timer completed track")
	}
	f.now.Store(s.Playback.ReferenceServerTime.Add(time.Second).UnixNano())
	rearmed.fire <- time.Unix(0, f.now.Load())
	if done := f.waitStatus(t, playback.Ended); done.Playback.Position != time.Second {
		t.Fatal(done.Playback)
	}
}
func TestPlayingSeekReplacesCompletionAndRetainsDuration(t *testing.T) {
	f := newCompletionFixture(t)
	f.add(t, "one", "demo", "tone", 5000)
	s := f.start(t, "one", false)
	oldEnd := <-f.timers
	seek, err := f.session.Control(f.ctx, "seek", "seek-playing", s.Version, 2*time.Second, "", false)
	if err != nil {
		t.Fatal(err)
	}
	<-f.timers
	oldEnd.fire <- time.Unix(0, f.now.Load())
	if got := f.state(t); got.Playback.Status != playback.Preparing || got.Playback.Generation <= s.Playback.Generation || got.Playback.Duration != 5*time.Second {
		t.Fatalf("seek timeline: %+v", got)
	}
	resumed := f.ready(t, seek)
	nextEnd := <-f.timers
	if nextEnd.delay != 3*time.Second {
		t.Fatalf("seek remaining duration: %s", nextEnd.delay)
	}
	f.now.Store(resumed.Playback.ReferenceServerTime.Add(3 * time.Second).UnixNano())
	nextEnd.fire <- time.Unix(0, f.now.Load())
	if got := f.waitStatus(t, playback.Ended); got.Playback.Position != 5*time.Second {
		t.Fatal(got.Playback)
	}
}
func TestCompletionStopsWithoutParticipantsOrNextReadiness(t *testing.T) {
	t.Run("no-participants", func(t *testing.T) {
		f := newCompletionFixture(t)
		f.add(t, "one", "demo", "tone", 1000)
		f.add(t, "two", "demo", "other", 1000)
		s := f.start(t, "one", true)
		if err := f.session.Leave(f.ctx); err != nil {
			t.Fatal(err)
		}
		done := f.finish(t, s)
		if done.Playback.CompletionReason != "No connected participants" || len(done.Queue) != 1 {
			t.Fatalf("unattended advance: %+v", done)
		}
	})
	t.Run("zero-ready", func(t *testing.T) {
		f := newCompletionFixture(t)
		f.add(t, "one", "demo", "tone", 1000)
		f.add(t, "two", "demo", "other", 1000)
		s := f.start(t, "one", true)
		timer := <-f.timers
		f.now.Store(s.Playback.ReferenceServerTime.Add(time.Second).UnixNano())
		timer.fire <- time.Unix(0, f.now.Load())
		next := f.waitStatus(t, playback.Preparing)
		readiness := <-f.timers
		readiness.fire <- time.Unix(0, f.now.Load())
		paused := f.waitStatus(t, playback.Paused)
		if paused.Playback.QueueItemID != "two" || paused.Playback.Generation != next.Playback.Generation || paused.Playback.PreparationFailure == "" || len(paused.Queue) != 1 {
			t.Fatalf("unready track skipped: %+v", paused)
		}
	})
}

func TestQueueSelectionRequiresPermissionAndKnownDemoDuration(t *testing.T) {
	f := newCompletionFixture(t)
	f.add(t, "unknown", "demo", "tone", 0)
	f.add(t, "external", "apple-music", "track", 0)
	for id, expected := range map[string]error{"unknown": ErrUnknownDuration, "external": ErrUnsupportedProvider} {
		before := f.state(t)
		if _, err := f.session.SelectQueue(f.ctx, id, "invalid-"+id, before.Version, true); !errors.Is(err, expected) {
			t.Fatalf("unsupported auto selection: %v", err)
		}
		if after := f.state(t); after.Version != before.Version || after.Playback.Generation != before.Playback.Generation {
			t.Fatal("rejected selection changed timeline")
		}
	}
	f.add(t, "demo", "demo", "tone", 1000)
	guest, _, s, err := f.room.Attach(f.ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guest.SelectQueue(f.ctx, "demo", "guest-play", s.Version, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guest enabled automatic playback: %v", err)
	}
}
