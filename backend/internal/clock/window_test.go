package clock

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestElapsedWindowOffsetAgingAndStaleness(t *testing.T) {
	var w Window
	w.Reset("server-a")
	base := int64(time.Hour)
	for i := 0; i < 5; i++ {
		t1 := base + int64(i)*int64(time.Millisecond)
		probe, err := w.Begin(t1)
		if err != nil {
			t.Fatal(err)
		}
		// Server origin is 40 ms ahead; each direction takes 2 ms.
		sample := Exchange{t1, t1 + int64(42*time.Millisecond), t1 + int64(43*time.Millisecond), t1 + int64(5*time.Millisecond)}
		if err := w.Accept("server-a", probe.ID, sample); err != nil {
			t.Fatal(err)
		}
	}
	now := base + int64(9*time.Millisecond)
	fresh, err := w.Estimate(now)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Offset != 40*time.Millisecond || fresh.RTT != 4*time.Millisecond {
		t.Fatalf("estimate: %+v", fresh)
	}
	aged, err := w.Estimate(now + int64(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if aged.Uncertainty <= fresh.Uncertainty {
		t.Fatal("uncertainty did not age")
	}
	if _, err := w.Estimate(now + int64(11*time.Second)); !errors.Is(err, ErrStaleEstimate) {
		t.Fatalf("stale: %v", err)
	}
	w.Reset("server-b")
	if _, err := w.Estimate(now); !errors.Is(err, ErrStaleEstimate) {
		t.Fatal("epoch reset retained samples")
	}
}
func TestWindowRejectsReplayMismatchesAndExpiredReplies(t *testing.T) {
	var w Window
	w.Reset("a")
	probe, err := w.Begin(100)
	if err != nil {
		t.Fatal(err)
	}
	sample := Exchange{100, 200, 201, 110}
	if err := w.Accept("b", probe.ID, sample); !errors.Is(err, ErrEpoch) {
		t.Fatal(err)
	}
	if err := w.Accept("a", probe.ID+1, sample); !errors.Is(err, ErrProbe) {
		t.Fatal(err)
	}
	if err := w.Accept("a", probe.ID, Exchange{101, 200, 201, 110}); !errors.Is(err, ErrProbe) {
		t.Fatal(err)
	}
	if err := w.Accept("a", probe.ID, sample); err != nil {
		t.Fatal(err)
	}
	if err := w.Accept("a", probe.ID, sample); !errors.Is(err, ErrProbe) {
		t.Fatal("replay accepted")
	}
	late, err := w.Begin(1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Accept("a", late.ID, Exchange{1000, 2000, 2001, 1000 + int64(ProbeTimeout) + 1}); !errors.Is(err, ErrProbe) {
		t.Fatalf("expired reply: %v", err)
	}
}
func TestElapsedArithmeticAndAsymmetricDelay(t *testing.T) {
	sample := Exchange{0, int64(19 * time.Millisecond), int64(20 * time.Millisecond), int64(21 * time.Millisecond)}
	rtt, offset, err := sample.Measure()
	if err != nil {
		t.Fatal(err)
	}
	// Actual offset is 10 ms; forward=9 ms and return=11 ms biases the
	// midpoint by -1 ms. RTT is not proof of symmetric paths.
	if rtt != 20*time.Millisecond || offset != 9*time.Millisecond {
		t.Fatalf("asymmetry: %s %s", rtt, offset)
	}
	if _, _, err := (Exchange{math.MinInt64, math.MaxInt64, math.MaxInt64, math.MinInt64 + 1}).Measure(); !errors.Is(err, ErrClockRange) {
		t.Fatalf("overflow: %v", err)
	}
	if _, err := (Estimate{Offset: 1}).ServerTime(math.MaxInt64); !errors.Is(err, ErrClockRange) {
		t.Fatal("mapping overflow accepted")
	}
}
func TestWindowBoundAndSafeLargeOffsets(t *testing.T) {
	var w Window
	w.Reset("a")
	for i := 0; i < 64; i++ {
		now := int64(i) * 1000
		probe, err := w.Begin(now)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Accept("a", probe.ID, Exchange{now, math.MaxInt64 - 1_000_000 + now, math.MaxInt64 - 1_000_000 + now, now + 10}); err != nil {
			t.Fatal(err)
		}
	}
	if w.Count() != MaxSamples {
		t.Fatalf("sample window grew: %d", w.Count())
	}
	if _, err := w.Estimate(64000); err != nil {
		t.Fatalf("large offset mean overflowed: %v", err)
	}
}
func TestTimelineUsesElapsedSourceAndDistinctIdentity(t *testing.T) {
	wall := time.Unix(1700000000, 0)
	elapsed := time.Second
	source, err := NewTimelineSource(wall, func() time.Duration { return elapsed })
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewTimelineSource(wall, func() time.Duration { return elapsed })
	if err != nil {
		t.Fatal(err)
	}
	if source.ID() == "" || source.ID() == other.ID() {
		t.Fatal("clock identity reused")
	}
	before := source.Time()
	wall = wall.Add(-24 * time.Hour) // A separate wall clock step cannot move elapsed time.
	elapsed += time.Second
	if source.Time().Sub(before) != time.Second {
		t.Fatal("wall clock step moved timeline")
	}
	if source.LegacyNanos(int64(time.Second)) != time.Unix(1700000001, 0).UnixNano() {
		t.Fatal("compatibility anchor moved")
	}
}

func TestDiscontinuityGuardInvalidatesStoppedElapsedClock(t *testing.T) {
	var guard Guard
	origin := time.Unix(1700000000, 0)
	if guard.Observe(origin, 0) {
		t.Fatal("initial observation invalidated clock")
	}
	if guard.Observe(origin.Add(time.Second), int64(time.Second)) {
		t.Fatal("normal progress invalidated clock")
	}
	if !guard.Observe(origin.Add(time.Hour), int64(time.Second)) {
		t.Fatal("simulated suspend did not invalidate clock")
	}
	if guard.Observe(origin.Add(time.Hour+time.Second), int64(2*time.Second)) {
		t.Fatal("guard did not rebase after discontinuity")
	}
	if !guard.Observe(origin.Add(-time.Hour), int64(3*time.Second)) {
		t.Fatal("backward wall step not detected")
	}
}

func TestProductionTimelineDoesNotReadAdjustedWallClockForProgress(t *testing.T) {
	wall := time.Unix(1700000000, 0)
	timeline, err := NewTimeline(func() time.Time { return wall })
	if err != nil {
		t.Fatal(err)
	}
	before := timeline.Now()
	wall = wall.Add(-24 * time.Hour)
	after := timeline.Now()
	if after < before || after-before > int64(time.Hour) {
		t.Fatal("adjusted wall source changed elapsed progress")
	}
}
