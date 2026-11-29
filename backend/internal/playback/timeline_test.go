package playback

import (
	"testing"
	"time"
)

func TestScheduledPositionAndDeadline(t *testing.T) {
	start := time.Unix(100, 0)
	s := State{Position: 2 * time.Second, Status: Scheduled, ReferenceServerTime: start, ScheduledStartTime: start}
	if got := s.ExpectedPosition(start.Add(-time.Second)); got != 2*time.Second {
		t.Fatal(got)
	}
	if got := s.ExpectedPosition(start.Add(3 * time.Second)); got != 5*time.Second {
		t.Fatal(got)
	}
	local := start.Add(-20 * time.Millisecond)
	if got := Deadline(local, start.Add(time.Second), 20*time.Millisecond); !got.Equal(start.Add(980 * time.Millisecond)) {
		t.Fatal(got)
	}
}

func TestKnownDurationClampsPredictedPosition(t *testing.T) {
	start := time.Unix(100, 0)
	for _, status := range []Status{Scheduled, Playing, Paused, Ended} {
		s := State{Status: status, Position: 2 * time.Second, Duration: 3 * time.Second, ReferenceServerTime: start, ScheduledStartTime: start}
		expected := 2 * time.Second
		if status == Playing || status == Scheduled {
			expected = 3 * time.Second
		}
		if got := s.ExpectedPosition(start.Add(time.Hour)); got != expected {
			t.Fatalf("status %d: %s", status, got)
		}
	}
}
