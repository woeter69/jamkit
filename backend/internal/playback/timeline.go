package playback

import "time"

type Status uint8

const (
	Idle Status = iota
	Preparing
	Scheduled
	Playing
	Paused
	Ended
)

type State struct {
	TrackID               string
	QueueItemID, Provider string
	Duration              time.Duration
	AutoAdvance           bool
	CompletionReason      string
	Position              time.Duration
	Status                Status
	ReferenceServerTime   time.Time
	ScheduledStartTime    time.Time
	Version               uint64
	Generation            uint64
	PreparationFailure    string
}

func (s State) ExpectedPosition(serverNow time.Time) time.Duration {
	position := s.Position
	if (s.Status == Playing || s.Status == Scheduled) && serverNow.After(s.ReferenceServerTime) {
		position += serverNow.Sub(s.ReferenceServerTime)
	}
	if s.Duration > 0 && position > s.Duration {
		return s.Duration
	}
	return position
}

// Deadline maps a server wall-clock timestamp to a client's local monotonic
// timeline using a recent offset estimate and a local time sample.
func Deadline(localNow time.Time, serverDeadline time.Time, serverMinusClient time.Duration) time.Time {
	return localNow.Add(serverDeadline.Sub(localNow.Add(serverMinusClient)))
}
