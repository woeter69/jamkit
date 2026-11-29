// Package clientstate validates the Go headless clients' stream recovery boundary.
package clientstate

import (
	"errors"

	pb "appljamkit/backend/gen/appljamkit/v1"
)

var (
	ErrEpoch    = errors.New("stream clock or room session changed")
	ErrRecovery = errors.New("invalid snapshot recovery boundary")
	ErrGap      = errors.New("room event sequence gap")
)

type Binding struct {
	RoomID                              string
	ClockID, SessionID                  string
	Sequence, Version                   uint64
	Recovering                          bool
	baselineVersion, baselineGeneration uint64
	initialized                         bool
}

// Apply returns false for a duplicate shared event. Private replies never
// advance the shared cursor. Recovery currently always uses a full snapshot.
func (b *Binding) Apply(e *pb.ServerEvent) (bool, error) {
	if e == nil || e.GetClockId() == "" || e.GetRoomSessionId() == "" || e.GetServerElapsedNanos() < 0 {
		return false, ErrEpoch
	}
	if snapshot := e.GetSnapshot(); snapshot != nil {
		if b.initialized {
			return false, ErrRecovery
		}
		if snapshot.GetRoomId() == "" || (b.RoomID != "" && b.RoomID != snapshot.GetRoomId()) {
			return false, ErrRecovery
		}
		b.RoomID = snapshot.GetRoomId()
		if snapshot.GetClockId() != e.GetClockId() || snapshot.GetRoomSessionId() != e.GetRoomSessionId() || snapshot.GetLastSequence() != e.GetSequence() || snapshot.GetStateVersion() != e.GetStateVersion() {
			return false, ErrRecovery
		}
		b.ClockID = e.GetClockId()
		b.SessionID = e.GetRoomSessionId()
		b.Sequence = snapshot.GetLastSequence()
		b.Version = snapshot.GetStateVersion()
		b.baselineVersion = b.Version
		b.baselineGeneration = snapshot.GetPlayback().GetGeneration()
		b.Recovering = true
		b.initialized = true
		if err := b.ValidatePlayback(snapshot.GetPlayback()); err != nil {
			return false, err
		}
		return true, nil
	}
	if !b.initialized || e.GetClockId() != b.ClockID || e.GetRoomSessionId() != b.SessionID {
		return false, ErrEpoch
	}
	if complete := e.GetRecoveryComplete(); complete != nil {
		if !b.Recovering || e.GetSequence() != 0 || complete.GetThroughSequence() != b.Sequence || complete.GetStateVersion() != b.baselineVersion || complete.GetPlaybackGeneration() != b.baselineGeneration {
			return false, ErrRecovery
		}
		b.Recovering = false
		return true, nil
	}
	switch e.Payload.(type) {
	case *pb.ServerEvent_ClockReply, *pb.ServerEvent_Error, *pb.ServerEvent_Heartbeat, *pb.ServerEvent_DriftAssessment:
		if e.GetSequence() != 0 {
			return false, ErrRecovery
		}
		return true, nil
	case *pb.ServerEvent_Presence, *pb.ServerEvent_Prepare, *pb.ServerEvent_Schedule, *pb.ServerEvent_Queue, *pb.ServerEvent_HostTransfer, *pb.ServerEvent_PlaybackState, *pb.ServerEvent_PermissionChange, *pb.ServerEvent_RoomEnded:
		if e.GetSequence() == 0 {
			return false, ErrRecovery
		}
	default:
		return false, ErrRecovery
	}
	if b.Recovering {
		return false, ErrRecovery
	}
	if e.GetSequence() <= b.Sequence {
		return false, nil
	}
	if e.GetSequence() != b.Sequence+1 {
		return false, ErrGap
	}
	if e.GetStateVersion() < b.Version {
		return false, ErrRecovery
	}
	if schedule := e.GetSchedule(); schedule != nil {
		if err := b.ValidatePlayback(schedule.GetState()); err != nil {
			return false, err
		}
		if schedule.GetGeneration() != schedule.GetState().GetGeneration() {
			return false, ErrRecovery
		}
	}
	if err := b.ValidatePlayback(e.GetPlaybackState()); err != nil {
		return false, err
	}
	b.Sequence = e.GetSequence()
	b.Version = e.GetStateVersion()
	return true, nil
}
func (b *Binding) ValidatePlayback(state *pb.PlaybackState) error {
	if state == nil {
		return nil
	}
	if state.GetClockId() != b.ClockID || state.GetRoomSessionId() != b.SessionID {
		return ErrEpoch
	}
	if state.GetReferenceServerElapsedNanos() < 0 || state.GetScheduledStartElapsedNanos() < 0 || state.GetPositionMillis() < 0 || state.GetPositionMillis() > 24*60*60*1000 {
		return ErrRecovery
	}
	duration := state.GetDurationMillis()
	if duration < 0 || duration > 24*60*60*1000 || (duration > 0 && state.GetPositionMillis() > duration) {
		return ErrRecovery
	}
	if state.GetAutoAdvance() && (state.GetProvider() != "demo" || duration == 0) {
		return ErrRecovery
	}
	if state.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_ENDED && (duration == 0 || state.GetPositionMillis() != duration) {
		return ErrRecovery
	}
	return nil
}
func (b *Binding) Stamp(e *pb.ClientEvent) error {
	if !b.initialized || b.Recovering {
		return ErrRecovery
	}
	e.ClockId = b.ClockID
	e.RoomSessionId = b.SessionID
	return nil
}
