package transport

import (
	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/room"
	"context"
	"errors"
	"fmt"
	"google.golang.org/protobuf/proto"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
	"appljamkit/backend/internal/clock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestServerTimelineSurvivesWallClockSteps(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	anchor := time.Unix(1700000000, 0)
	var wall, elapsed atomic.Int64
	wall.Store(anchor.UnixNano())
	elapsed.Store(int64(time.Second))
	service := NewDemoServer(ctx, func() time.Time { return time.Unix(0, wall.Load()) }, "secret")
	timeline, err := clock.NewTimelineSource(anchor, func() time.Duration { return time.Duration(elapsed.Load()) })
	if err != nil {
		t.Fatal(err)
	}
	service.timeline = timeline
	service.roomConfig.Now = timeline.Time
	incoming := metadata.NewIncomingContext(ctx, metadata.Pairs("x-demo-user", "alice", "authorization", "Bearer secret"))
	created, err := service.CreateRoom(incoming, &pb.CreateRoomRequest{Name: "Clock"})
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	r := service.rooms[created.GetRoomId()]
	service.mu.Unlock()
	_, snapshot, err := r.Join(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = r.Start(ctx, "alice", "tone", "start", snapshot.Version)
	if err != nil {
		t.Fatal(err)
	}
	wall.Store(anchor.Add(-24 * time.Hour).UnixNano())
	elapsed.Store(int64(1100 * time.Millisecond))
	snapshot, err = r.Ready(ctx, "alice", snapshot.Playback.Generation)
	if err != nil {
		t.Fatal(err)
	}
	before := service.encodeState(snapshot)
	if before.GetPlayback().GetScheduledStartElapsedNanos() != int64(1600*time.Millisecond) {
		t.Fatalf("wall jump moved schedule: %v", before)
	}
	wall.Store(anchor.Add(24 * time.Hour).UnixNano())
	elapsed.Store(int64(2 * time.Second))
	after, err := service.GetRoomState(incoming, &pb.GetRoomStateRequest{RoomId: created.GetRoomId()})
	if err != nil {
		t.Fatal(err)
	}
	if after.GetClockId() != before.GetClockId() || after.GetRoomSessionId() != before.GetRoomSessionId() || after.GetPlayback().GetScheduledStartElapsedNanos() != before.GetPlayback().GetScheduledStartElapsedNanos() {
		t.Fatal("wall jump changed scheduling identity/reference")
	}
	if position := snapshot.Playback.ExpectedPosition(timeline.Time()); position != 400*time.Millisecond {
		t.Fatalf("wall jump changed position: %s", position)
	}
}
func TestElapsedStreamBarrierClockProbesAndWrongEpoch(t *testing.T) {
	f := newTestService(t)
	stream, err := f.client.Connect(f.user("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: f.roomID, ParticipantId: "alice", UseElapsedTime: true, KnownClockId: "obsolete", KnownRoomSessionId: "obsolete"}}}); err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	var binding clientstate.Binding
	if _, err := binding.Apply(first); err != nil {
		t.Fatal(err)
	}
	complete, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := binding.Apply(complete); err != nil {
		t.Fatal(err)
	}
	probe := &pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ProbeId: 1, ClientSendElapsedNanos: 100}}}
	if err := binding.Stamp(probe); err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(probe); err != nil {
		t.Fatal(err)
	}
	reply, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := binding.Apply(reply); err != nil {
		t.Fatal(err)
	}
	sample := reply.GetClockReply()
	if sample == nil || sample.GetProbeId() != 1 || sample.GetClientSendElapsedNanos() != 100 || sample.GetServerReceiveElapsedNanos() < 0 || sample.GetServerSendElapsedNanos() < sample.GetServerReceiveElapsedNanos() {
		t.Fatalf("clock reply: %v", reply)
	}
	old := &pb.ClientEvent{ClockId: "obsolete", RoomSessionId: binding.SessionID, RequestId: "stale-play", ExpectedStateVersion: first.GetStateVersion(), Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: "must-not-play"}}}
	if err := stream.Send(old); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("old epoch accepted: %v", err)
	}
	f.service.mu.Lock()
	r := f.service.rooms[f.roomID]
	f.service.mu.Unlock()
	snapshot, err := r.State(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Playback.TrackID != "" {
		t.Fatal("foreign epoch command mutated room")
	}
}

func TestFullRecoverySnapshotFitsMessageBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	service := NewDemoServer(ctx, time.Now, "secret")
	host := fmt.Sprintf("%0128d", 0)
	r, err := room.New(ctx, "budget", host, room.Config{Now: service.timeline.Time, OutboundCapacity: 512})
	if err != nil {
		t.Fatal(err)
	}
	var snapshot room.Snapshot
	for i := 0; i < 32; i++ {
		_, snapshot, err = r.Join(ctx, fmt.Sprintf("%0128d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 128; i++ {
		snapshot, err = r.MutateQueue(ctx, host, fmt.Sprintf("add-%d", i), snapshot.Version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: fmt.Sprintf("%064d", i), Provider: strings.Repeat("p", 32), TrackID: strings.Repeat("t", 256)}})
		if errors.Is(err, queue.ErrFull) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err = r.Start(ctx, host, strings.Repeat("t", 256), "play", snapshot.Version)
	if err != nil {
		t.Fatal(err)
	}
	frame := service.tag(&pb.ServerEvent{Sequence: snapshot.Sequence, StateVersion: snapshot.Version, Payload: &pb.ServerEvent_Snapshot{Snapshot: service.encodeState(snapshot)}}, snapshot.SessionID)
	encoded, err := proto.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 64*1024 {
		t.Fatalf("valid room cannot recover: snapshot has %d bytes", len(encoded))
	}
	if len(snapshot.Queue) == 0 || len(snapshot.Participants) != 32 {
		t.Fatal("test did not fill snapshot")
	}
}

func TestElapsedDriftUsesObservationTime(t *testing.T) {
	f := newTestService(t)
	var elapsed atomic.Int64
	elapsed.Store(int64(time.Second))
	timeline, err := clock.NewTimelineSource(time.Now(), func() time.Duration { return time.Duration(elapsed.Load()) })
	if err != nil {
		t.Fatal(err)
	}
	fire := make(chan time.Time, 1)
	f.service.timeline = timeline
	f.service.roomConfig.Now = timeline.Time
	f.service.roomConfig.After = func(time.Duration) <-chan time.Time { return fire }
	created, err := f.client.CreateRoom(f.user("alice"), &pb.CreateRoomRequest{Name: "Drift timestamp"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.client.Connect(f.user("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.GetRoomId(), ParticipantId: "alice", UseElapsedTime: true}}}); err != nil {
		t.Fatal(err)
	}
	var binding clientstate.Binding
	receive := func(predicate func(*pb.ServerEvent) bool) *pb.ServerEvent {
		t.Helper()
		for {
			e, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := binding.Apply(e); err != nil {
				t.Fatal(err)
			}
			if e.GetError() != nil {
				t.Fatalf("room error: %v", e.GetError())
			}
			if predicate(e) {
				return e
			}
		}
	}
	receive(func(e *pb.ServerEvent) bool { return e.GetRecoveryComplete() != nil })
	send := func(e *pb.ClientEvent) {
		t.Helper()
		if err := binding.Stamp(e); err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(e); err != nil {
			t.Fatal(err)
		}
	}
	send(&pb.ClientEvent{RequestId: "play", ExpectedStateVersion: binding.Version, Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: "tone"}}})
	prepare := receive(func(e *pb.ServerEvent) bool { return e.GetPrepare() != nil })
	send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: prepare.GetPrepare().GetGeneration(), Ready: true}}})
	schedule := receive(func(e *pb.ServerEvent) bool { return e.GetSchedule() != nil })
	start := schedule.GetSchedule().GetState().GetScheduledStartElapsedNanos()
	elapsed.Store(start + int64(2*time.Second))
	fire <- timeline.Time()
	playing := receive(func(e *pb.ServerEvent) bool {
		return e.GetPlaybackState().GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING
	})
	send(&pb.ClientEvent{Payload: &pb.ClientEvent_Drift{Drift: &pb.DriftReport{PlaybackStateVersion: playing.GetPlaybackState().GetStateVersion(), ReportedPositionMillis: 1400, ObservedServerElapsedNanos: start + int64(1400*time.Millisecond), CanSeek: true}}})
	assessment := receive(func(e *pb.ServerEvent) bool { return e.GetDriftAssessment() != nil }).GetDriftAssessment()
	if assessment.GetPlaybackStateVersion() != playing.GetPlaybackState().GetStateVersion() || assessment.GetObservedServerElapsedNanos() != start+int64(1400*time.Millisecond) || assessment.GetDriftMillis() != 0 || assessment.GetExpectedPositionMillis() != 1400 || assessment.GetAction() != pb.DriftAction_DRIFT_ACTION_IGNORE {
		t.Fatalf("network delay counted as drift: %v", assessment)
	}
}

func TestGRPCDemoCompletionAdvancementAndEndedRecovery(t *testing.T) {
	f := newTestService(t)
	f.service.roomConfig.LeadTime = 10 * time.Millisecond
	created, err := f.client.CreateRoom(f.user("alice"), &pb.CreateRoomRequest{Name: "Completion"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.client.Connect(f.user("alice"))
	if err != nil {
		t.Fatal(err)
	}
	open := func() {
		t.Helper()
		if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.GetRoomId(), ParticipantId: "alice", UseElapsedTime: true}}}); err != nil {
			t.Fatal(err)
		}
	}
	open()
	var binding clientstate.Binding
	receive := func(predicate func(*pb.ServerEvent) bool) *pb.ServerEvent {
		t.Helper()
		for {
			e, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := binding.Apply(e); err != nil {
				t.Fatal(err)
			}
			if e.GetError() != nil {
				t.Fatalf("room command: %v", e.GetError())
			}
			if predicate(e) {
				return e
			}
		}
	}
	send := func(e *pb.ClientEvent) {
		t.Helper()
		if err := binding.Stamp(e); err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(e); err != nil {
			t.Fatal(err)
		}
	}
	receive(func(e *pb.ServerEvent) bool { return e.GetRecoveryComplete() != nil })
	for _, id := range []string{"one", "two"} {
		send(&pb.ClientEvent{RequestId: "add-" + id, ExpectedStateVersion: binding.Version, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: id, Provider: "demo", TrackId: "same-tone", DurationMillis: 50}}}})
		queue := receive(func(e *pb.ServerEvent) bool { return e.GetQueue() != nil }).GetQueue()
		if queue.GetItems()[len(queue.GetItems())-1].GetDurationMillis() != 50 {
			t.Fatal("duration lost in queue encoding")
		}
	}
	send(&pb.ClientEvent{RequestId: "select", ExpectedStateVersion: binding.Version, Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{QueueItemId: "one", AutoAdvance: true}}})
	var generation uint64
	for _, id := range []string{"one", "two"} {
		prepare := receive(func(e *pb.ServerEvent) bool { return e.GetPrepare() != nil }).GetPrepare()
		if !prepare.GetAutoAdvance() || prepare.GetQueueItemId() != id || prepare.GetDurationMillis() != 50 || prepare.GetProvider() != "demo" || prepare.GetGeneration() <= generation {
			t.Fatalf("prepare metadata: %v", prepare)
		}
		generation = prepare.GetGeneration()
		send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: generation, Ready: true}}})
		schedule := receive(func(e *pb.ServerEvent) bool { return e.GetSchedule() != nil }).GetSchedule().GetState()
		if !schedule.GetAutoAdvance() || schedule.GetDurationMillis() != 50 || schedule.GetQueueItemId() != id {
			t.Fatalf("schedule metadata: %v", schedule)
		}
		done := receive(func(e *pb.ServerEvent) bool {
			return e.GetPlaybackState().GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_ENDED
		}).GetPlaybackState()
		if done.GetPositionMillis() != 50 || done.GetQueueItemId() != id {
			t.Fatalf("ended timeline: %v", done)
		}
		if id == "two" && done.GetCompletionReason() != "Queue exhausted" {
			t.Fatalf("completion reason: %v", done)
		}
	}
	// Track completion leaves the room alive. A new stream recovers Ended, and
	// its completion boundary still binds the last playback generation.
	stream, err = f.client.Connect(f.user("alice"))
	if err != nil {
		t.Fatal(err)
	}
	binding = clientstate.Binding{}
	open()
	snapshot := receive(func(e *pb.ServerEvent) bool { return e.GetSnapshot() != nil }).GetSnapshot()
	if snapshot.GetPlayback().GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_ENDED || snapshot.GetPlayback().GetGeneration() != generation || len(snapshot.GetQueue().GetItems()) != 0 {
		t.Fatalf("ended recovery: %v", snapshot)
	}
	receive(func(e *pb.ServerEvent) bool { return e.GetRecoveryComplete() != nil })
}
