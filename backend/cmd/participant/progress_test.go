package main

import (
	"errors"
	"testing"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
)

func TestBootstrapReconcilesLostRepliesWithoutResurrectingCommands(t *testing.T) {
	item := &pb.QueueItem{Id: "demo-track", Provider: "demo", TrackId: "tone", AddedBy: "alice"}
	queued := &pb.RoomState{HostId: "alice", Queue: &pb.QueueState{Items: []*pb.QueueItem{item}}}
	pending := &bootstrapProgress{queueSent: true}
	if err := pending.recover("alice", "tone", queued); err != nil || !pending.queueDone {
		t.Fatalf("lost add reply not reconciled: %+v %v", pending, err)
	}
	pending.playSent = true
	queued.Playback = &pb.PlaybackState{TrackId: "tone", Status: pb.PlaybackStatus_PLAYBACK_STATUS_PAUSED}
	if err := pending.recover("alice", "tone", queued); err != nil || !pending.suppressed {
		t.Fatalf("pause was not preserved: %+v %v", pending, err)
	}
	ambiguous := &bootstrapProgress{queueSent: true}
	if err := ambiguous.recover("alice", "tone", &pb.RoomState{HostId: "alice"}); !errors.Is(err, clientstate.ErrCommandUncertain) {
		t.Fatalf("uncertain add was silently replayable: %v", err)
	}
	removed := &bootstrapProgress{queueSent: true, queueDone: true}
	if err := removed.recover("alice", "tone", &pb.RoomState{HostId: "alice"}); err != nil || !removed.suppressed {
		t.Fatal("confirmed removed item would be resurrected")
	}
}

func TestBootstrapDoesNotAdoptDifferentDuration(t *testing.T) {
	progress := &bootstrapProgress{queueSent: true, durationMillis: 2000}
	snapshot := &pb.RoomState{HostId: "alice", Queue: &pb.QueueState{Items: []*pb.QueueItem{{Id: "demo-track", Provider: "demo", TrackId: "tone", AddedBy: "alice", DurationMillis: 1000}}}}
	if err := progress.recover("alice", "tone", snapshot); err == nil {
		t.Fatal("recovery adopted a queue entry with a different declared duration")
	}
}
