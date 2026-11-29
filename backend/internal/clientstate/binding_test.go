package clientstate

import (
	"errors"
	"testing"

	pb "appljamkit/backend/gen/appljamkit/v1"
)

func testSnapshot() *pb.ServerEvent {
	return &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Sequence: 4, StateVersion: 3, Payload: &pb.ServerEvent_Snapshot{Snapshot: &pb.RoomState{RoomId: "room", ClockId: "clock", RoomSessionId: "session", LastSequence: 4, StateVersion: 3}}}
}
func testComplete() *pb.ServerEvent {
	return &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Payload: &pb.ServerEvent_RecoveryComplete{RecoveryComplete: &pb.RecoveryComplete{ThroughSequence: 4, StateVersion: 3}}}
}
func TestRecoveryBoundarySequencesAndEpochFencing(t *testing.T) {
	var binding Binding
	if _, err := binding.Apply(testSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := binding.Stamp(&pb.ClientEvent{}); !errors.Is(err, ErrRecovery) {
		t.Fatal("mutation allowed before recovery boundary")
	}
	if _, err := binding.Apply(&pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Sequence: 5, StateVersion: 4, Payload: &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: "new", Joined: true}}}); !errors.Is(err, ErrRecovery) {
		t.Fatal("live event allowed before recovery boundary")
	}
	if _, err := binding.Apply(testComplete()); err != nil {
		t.Fatal(err)
	}
	command := &pb.ClientEvent{}
	if err := binding.Stamp(command); err != nil || command.GetClockId() != "clock" || command.GetRoomSessionId() != "session" {
		t.Fatalf("stamp: %v %v", command, err)
	}
	private := &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", StateVersion: 99, Payload: &pb.ServerEvent_ClockReply{ClockReply: &pb.ClockReply{ProbeId: 1}}}
	if _, err := binding.Apply(private); err != nil {
		t.Fatal(err)
	}
	if binding.Sequence != 4 || binding.Version != 3 {
		t.Fatal("private reply advanced shared cursor")
	}
	event := &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Sequence: 5, StateVersion: 4, Payload: &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: "new", Joined: true}}}
	if applied, err := binding.Apply(event); err != nil || !applied {
		t.Fatal(err)
	}
	if applied, err := binding.Apply(event); err != nil || applied {
		t.Fatal("duplicate event applied twice")
	}
	event.Sequence = 7
	if _, err := binding.Apply(event); !errors.Is(err, ErrGap) {
		t.Fatalf("gap accepted: %v", err)
	}
	event.ClockId = "another"
	if _, err := binding.Apply(event); !errors.Is(err, ErrEpoch) {
		t.Fatal("foreign clock event accepted")
	}
}
func TestRecoveryRejectsMismatchedBarrierAndPlayback(t *testing.T) {
	var binding Binding
	if _, err := binding.Apply(testSnapshot()); err != nil {
		t.Fatal(err)
	}
	complete := testComplete()
	complete.GetRecoveryComplete().ThroughSequence = 5
	if _, err := binding.Apply(complete); !errors.Is(err, ErrRecovery) {
		t.Fatal("wrong barrier accepted")
	}
	if _, err := binding.Apply(testComplete()); err != nil {
		t.Fatal(err)
	}
	if err := binding.ValidatePlayback(&pb.PlaybackState{ClockId: "clock", RoomSessionId: "old-session"}); !errors.Is(err, ErrEpoch) {
		t.Fatal("foreign playback accepted")
	}
}

func TestPrivateAndSharedSequenceClassesCannotBeMixed(t *testing.T) {
	var binding Binding
	if _, err := binding.Apply(testSnapshot()); err != nil {
		t.Fatal(err)
	}
	if _, err := binding.Apply(testComplete()); err != nil {
		t.Fatal(err)
	}
	private := &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Sequence: 5, StateVersion: 4, Payload: &pb.ServerEvent_ClockReply{ClockReply: &pb.ClockReply{}}}
	if _, err := binding.Apply(private); !errors.Is(err, ErrRecovery) {
		t.Fatal("private response consumed room sequence")
	}
	shared := &pb.ServerEvent{ClockId: "clock", RoomSessionId: "session", Payload: &pb.ServerEvent_Schedule{Schedule: &pb.PlaybackSchedule{State: &pb.PlaybackState{ClockId: "clock", RoomSessionId: "session"}}}}
	if _, err := binding.Apply(shared); !errors.Is(err, ErrRecovery) {
		t.Fatal("unsequenced schedule accepted")
	}
}

func TestPlaybackDurationAndCompletionValidation(t *testing.T) {
	binding := Binding{ClockID: "clock", SessionID: "session"}
	for _, state := range []*pb.PlaybackState{
		{DurationMillis: -1},
		{DurationMillis: 24*60*60*1000 + 1},
		{DurationMillis: 1000, PositionMillis: 1001},
		{Provider: "apple-music", DurationMillis: 1000, AutoAdvance: true},
		{Provider: "demo", AutoAdvance: true},
		{Status: pb.PlaybackStatus_PLAYBACK_STATUS_ENDED},
		{Status: pb.PlaybackStatus_PLAYBACK_STATUS_ENDED, DurationMillis: 1000, PositionMillis: 999},
	} {
		state.ClockId = "clock"
		state.RoomSessionId = "session"
		if err := binding.ValidatePlayback(state); !errors.Is(err, ErrRecovery) {
			t.Fatalf("invalid completion accepted: %v %v", state, err)
		}
	}
	if err := binding.ValidatePlayback(&pb.PlaybackState{ClockId: "clock", RoomSessionId: "session", Status: pb.PlaybackStatus_PLAYBACK_STATUS_ENDED, DurationMillis: 1000, PositionMillis: 1000}); err != nil {
		t.Fatal(err)
	}
}
