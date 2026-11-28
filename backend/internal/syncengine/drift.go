package syncengine

import "time"

type Action uint8

const (
	Ignore Action = iota
	Observe
	SuggestSeek
)

type Assessment struct {
	Drift            time.Duration
	ExpectedPosition time.Duration
	Action           Action
	CorrectionCount  uint64
}

type Policy struct {
	consecutive     int
	previousSign    int
	lastSuggestion  time.Time
	correctionCount uint64
}

// Assess treats thresholds as initial experimental values. It suggests a
// provider-supported seek; no protected audio or playback rate is modified.
func (p *Policy) Assess(now time.Time, expected, reported, uncertainty time.Duration, canSeek bool) Assessment {
	if expected < 0 {
		expected = 0
	}
	drift := reported - expected
	result := Assessment{Drift: drift, ExpectedPosition: expected, Action: Observe, CorrectionCount: p.correctionCount}
	absolute := drift
	if absolute < 0 {
		absolute = -absolute
	}
	if absolute < 50*time.Millisecond {
		p.consecutive = 0
		p.previousSign = 0
		result.Action = Ignore
		return result
	}
	if absolute < 150*time.Millisecond || uncertainty > 50*time.Millisecond || !canSeek {
		p.consecutive = 0
		p.previousSign = 0
		return result
	}
	sign := 1
	if drift < 0 {
		sign = -1
	}
	if sign != p.previousSign {
		p.consecutive = 0
	}
	p.previousSign = sign
	p.consecutive++
	if absolute < 500*time.Millisecond && p.consecutive < 3 {
		return result
	}
	if !p.lastSuggestion.IsZero() && now.Sub(p.lastSuggestion) < 5*time.Second {
		return result
	}
	p.lastSuggestion = now
	p.consecutive = 0
	p.correctionCount++
	result.Action = SuggestSeek
	result.CorrectionCount = p.correctionCount
	return result
}
