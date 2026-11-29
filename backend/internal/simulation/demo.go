package simulation

import (
	"context"
	"fmt"
	"time"

	"appljamkit/backend/internal/clock"
	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/room"
)

type ParticipantResult struct {
	ID                                string
	ClockOffset, EstimatedOffset, RTT time.Duration
	ScheduledLocal                    time.Time
	PositionAtObservation             time.Duration
}
type Result struct {
	RoomID, TrackID     string
	ServerStart         time.Time
	Version             uint64
	Participants        []ParticipantResult
	MaximumPositionSkew time.Duration
}

// RunThreeParticipantDemo is a deterministic in-process multiplayer scenario.
// The transport and audio provider are virtual; no audio timing claim follows.
func RunThreeParticipantDemo(ctx context.Context) (Result, error) {
	serverNow := time.Unix(1_700_000_000, 0)
	r, err := room.New(ctx, "demo-room", "alice", room.Config{Now: func() time.Time { return serverNow }, LeadTime: 500 * time.Millisecond})
	if err != nil {
		return Result{}, err
	}
	clients := []struct {
		id     string
		offset time.Duration
	}{
		{"alice", -32 * time.Millisecond}, {"bob", 47 * time.Millisecond}, {"carol", -91 * time.Millisecond},
	}
	channels := make([]<-chan room.Event, 0, len(clients))
	var snapshot room.Snapshot
	for _, client := range clients {
		ch, state, err := r.Join(ctx, client.id)
		if err != nil {
			return Result{}, err
		}
		channels = append(channels, ch)
		snapshot = state
	}
	snapshot, err = r.Start(ctx, "alice", "demo:tone-A", "demo-start-1", snapshot.Version)
	if err != nil {
		return Result{}, err
	}
	prepareVersion := snapshot.Playback.Generation
	for _, client := range clients {
		snapshot, err = r.Ready(ctx, client.id, prepareVersion)
		if err != nil {
			return Result{}, err
		}
	}
	if snapshot.Playback.Status != playback.Scheduled {
		return Result{}, fmt.Errorf("playback not scheduled")
	}
	result := Result{RoomID: snapshot.ID, TrackID: snapshot.Playback.TrackID, ServerStart: snapshot.Playback.ScheduledStartTime, Version: snapshot.Version}
	observation := result.ServerStart.Add(250 * time.Millisecond)
	var minPosition, maxPosition time.Duration
	for i, client := range clients {
		// Client clock = server clock + offset. Timestamps are intentionally
		// represented as wall clocks; local deadlines use time.Add below.
		clientNow := serverNow.Add(client.offset)
		var samples []clock.Sample
		for _, delay := range []time.Duration{8 * time.Millisecond, 10 * time.Millisecond, 120 * time.Millisecond} {
			samples = append(samples, clock.Sample{
				T1: clientNow,
				T2: serverNow.Add(delay),
				T3: serverNow.Add(delay + time.Millisecond),
				T4: clientNow.Add(2*delay + time.Millisecond),
			})
		}
		estimate, err := clock.EstimateSamples(samples)
		if err != nil {
			return Result{}, err
		}
		localDeadline := playback.Deadline(clientNow, result.ServerStart, estimate.Offset)
		localObservation := observation.Add(client.offset)
		position := localObservation.Sub(localDeadline)
		if position < 0 {
			position = 0
		}
		if i == 0 || position < minPosition {
			minPosition = position
		}
		if i == 0 || position > maxPosition {
			maxPosition = position
		}
		result.Participants = append(result.Participants, ParticipantResult{ID: client.id, ClockOffset: client.offset, EstimatedOffset: estimate.Offset, RTT: estimate.RTT, ScheduledLocal: localDeadline, PositionAtObservation: position})
		// The room has emitted the schedule to each independent subscriber.
		found := false
		for len(channels[i]) > 0 {
			if event := <-channels[i]; event.Kind == room.Scheduled && event.Start.Equal(result.ServerStart) {
				found = true
			}
		}
		if !found {
			return Result{}, fmt.Errorf("%s missed schedule", client.id)
		}
	}
	result.MaximumPositionSkew = maxPosition - minPosition
	return result, nil
}
