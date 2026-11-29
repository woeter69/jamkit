package clock

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// Timeline has one process-local elapsed clock and a random identity. The wall
// anchor is used only to populate the original v1 compatibility fields.
type Timeline struct {
	id      string
	anchor  time.Time
	elapsed func() time.Duration
}

// NewTimeline uses wallNow only for the compatibility anchor. Elapsed progress
// always comes from a retained Go monotonic origin, even if wallNow is adjusted.
func NewTimeline(wallNow func() time.Time) (*Timeline, error) {
	if wallNow == nil {
		wallNow = time.Now
	}
	origin := time.Now()
	anchor := wallNow()
	return NewTimelineSource(anchor, func() time.Duration { return time.Since(origin) })
}

// NewTimelineSource supports deterministic clocks. elapsed must be monotonic
// and nonnegative. Production uses NewTimeline(time.Now).
func NewTimelineSource(anchor time.Time, elapsed func() time.Duration) (*Timeline, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	return &Timeline{id: hex.EncodeToString(id[:]), anchor: anchor.Round(0), elapsed: elapsed}, nil
}
func (t *Timeline) ID() string { return t.id }
func (t *Timeline) Now() int64 { return int64(t.elapsed()) }

// Time is an internal representation of an elapsed instant, not a UTC date.
func (t *Timeline) Time() time.Time { return time.Unix(0, t.Now()) }
func (t *Timeline) LegacyNanos(elapsed int64) int64 {
	return t.anchor.Add(time.Duration(elapsed)).UnixNano()
}
