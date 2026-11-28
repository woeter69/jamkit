package clock

import (
	"testing"
	"time"
)

func TestEstimateRejectsHighDelay(t *testing.T) {
	base := time.Unix(100, 0)
	makeSample := func(out, back time.Duration) Sample {
		return Sample{base, base.Add(out + 20*time.Millisecond), base.Add(out + 21*time.Millisecond + 20*time.Millisecond), base.Add(out + 21*time.Millisecond + back)}
	}
	e, err := EstimateSamples([]Sample{makeSample(10*time.Millisecond, 10*time.Millisecond), makeSample(11*time.Millisecond, 9*time.Millisecond), makeSample(150*time.Millisecond, 10*time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	if e.Offset < 19*time.Millisecond || e.Offset > 21*time.Millisecond {
		t.Fatalf("offset %v", e.Offset)
	}
	if e.Samples != 2 {
		t.Fatalf("samples %d", e.Samples)
	}
}
