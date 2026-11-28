package syncengine

import (
	"testing"
	"time"
)

func TestDriftBandsPersistenceCooldownAndCapability(t *testing.T) {
	now := time.Unix(100, 0)
	p := &Policy{}
	check := func(drift time.Duration, uncertainty time.Duration, seek bool, want Action) {
		t.Helper()
		got := p.Assess(now, time.Second, time.Second+drift, uncertainty, seek)
		if got.Action != want || got.Drift != drift {
			t.Fatalf("drift %v: %+v want %v", drift, got, want)
		}
	}
	check(49*time.Millisecond, 0, true, Ignore)
	check(100*time.Millisecond, 0, true, Observe)
	check(200*time.Millisecond, 0, true, Observe)
	check(200*time.Millisecond, 0, true, Observe)
	check(200*time.Millisecond, 0, true, SuggestSeek)
	check(600*time.Millisecond, 0, true, Observe) // cooldown
	now = now.Add(6 * time.Second)
	check(600*time.Millisecond, 60*time.Millisecond, true, Observe)
	check(600*time.Millisecond, 0, false, Observe)
	check(600*time.Millisecond, 0, true, SuggestSeek)
	if got := p.Assess(now, time.Second, 100*time.Millisecond, 0, true); got.Action != Observe {
		t.Fatalf("sign reversal during cooldown: %+v", got)
	}
}

func TestDriftSignMustPersist(t *testing.T) {
	p := &Policy{}
	now := time.Unix(100, 0)
	for _, drift := range []time.Duration{200 * time.Millisecond, -200 * time.Millisecond, 200 * time.Millisecond} {
		if got := p.Assess(now, time.Second, time.Second+drift, 0, true); got.Action != Observe {
			t.Fatalf("oscillating drift: %+v", got)
		}
	}
}
