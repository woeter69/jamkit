package playback

import "time"

type Status uint8

const (
	Idle Status = iota
	Preparing
	Scheduled
	Playing
	Paused
)

type State struct {
	TrackID             string
	Position            time.Duration
	Status              Status
	ReferenceServerTime time.Time
	ScheduledStartTime  time.Time
	Version             uint64
}

func (s State) ExpectedPosition(serverNow time.Time) time.Duration {
	if s.Status == Scheduled && serverNow.Before(s.ScheduledStartTime) {
		return s.Position
	}
	if s.Status == Playing || s.Status == Scheduled {
		if serverNow.After(s.ReferenceServerTime) {
			return s.Position + serverNow.Sub(s.ReferenceServerTime)
		}
	}
	return s.Position
}

// Deadline maps a server wall-clock timestamp to a client's local monotonic
// timeline using a recent offset estimate and a local time sample.
func Deadline(localNow time.Time, serverDeadline time.Time, serverMinusClient time.Duration) time.Time {
	return localNow.Add(serverDeadline.Sub(localNow.Add(serverMinusClient)))
}
