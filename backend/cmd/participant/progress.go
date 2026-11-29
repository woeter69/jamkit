package main

import (
	"fmt"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
)

// bootstrapProgress is retained across connection attempts. A reconnect never
// recreates the room or blindly replays an unacknowledged mutation.
type bootstrapProgress struct {
	durationMillis                             int64
	clockID, sessionID                         string
	sequence                                   uint64
	queueSent, queueDone, playSent, suppressed bool
}

func (p *bootstrapProgress) observeQueue(user, track string, queue *pb.QueueState) error {
	found := false
	for _, item := range queue.GetItems() {
		if item.GetId() != "demo-track" {
			continue
		}
		if item.GetProvider() != "demo" || item.GetTrackId() != track || item.GetAddedBy() != user || item.GetDurationMillis() != p.durationMillis {
			return fmt.Errorf("demo queue item belongs to a different intent")
		}
		found = true
	}
	if found {
		p.queueSent = true
		p.queueDone = true
	} else if p.queueDone {
		p.suppressed = true
	}
	return nil
}
func (p *bootstrapProgress) recover(user, track string, snapshot *pb.RoomState) error {
	if track == "" {
		return nil
	}
	// Any selected timeline is authoritative, including a pause or a different
	// track selected while this client was offline. Do not restart it.
	if snapshot.GetPlayback().GetTrackId() != "" {
		p.suppressed = true
	}
	if err := p.observeQueue(user, track, snapshot.GetQueue()); err != nil {
		return err
	}
	if snapshot.GetHostId() != user && !snapshot.GetCollaborativePlayback() {
		p.suppressed = true
	}
	if !p.suppressed && ((p.queueSent && !p.queueDone) || p.playSent) {
		return clientstate.ErrCommandUncertain
	}
	return nil
}
