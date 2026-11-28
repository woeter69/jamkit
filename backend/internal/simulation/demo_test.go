package simulation

import (
	"context"
	"testing"
	"time"
)

func TestThreeParticipantSchedule(t *testing.T) {
	result, err := RunThreeParticipantDemo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Participants) != 3 {
		t.Fatalf("participants %d", len(result.Participants))
	}
	if result.MaximumPositionSkew != 0 {
		t.Fatalf("virtual playback skew %v", result.MaximumPositionSkew)
	}
	for _, p := range result.Participants {
		if p.EstimatedOffset != -p.ClockOffset {
			t.Fatalf("%s offset: got %v want %v", p.ID, p.EstimatedOffset, -p.ClockOffset)
		}
		if p.PositionAtObservation != 250*time.Millisecond {
			t.Fatalf("%s position: %v", p.ID, p.PositionAtObservation)
		}
	}
}
