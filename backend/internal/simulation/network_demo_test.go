package simulation

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"time"
)

func TestTLSLoopbackDemo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := RunNetworkDemo(ctx)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("sandbox forbids loopback sockets")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Participants) != 3 {
		t.Fatalf("participants: %d", len(result.Participants))
	}
	if result.QueueItems != 1 || !result.RecoveredAfterReconnect {
		t.Fatalf("queue/recovery: %+v", result)
	}
	if !result.SuggestedSeek || result.InjectedDriftAssessment < 500*time.Millisecond {
		t.Fatalf("drift assessment: %+v", result)
	}
	if result.ScheduledServerTime.IsZero() {
		t.Fatal("missing schedule")
	}
	for _, p := range result.Participants {
		if p.ActualLocalTrigger.IsZero() {
			t.Fatalf("%s did not trigger", p.ID)
		}
		if p.RTT < 0 || p.ClockUncertainty < 0 {
			t.Fatalf("%s invalid clock estimate", p.ID)
		}
	}
}
