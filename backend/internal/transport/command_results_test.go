package transport

import (
	pb "appljamkit/backend/gen/appljamkit/v1"
	"testing"
)

func TestOptInCommandResultsAndLegacyStreamCompatibility(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "legacy"
		if enabled {
			name = "confirmations"
		}
		t.Run(name, func(t *testing.T) {
			f := newTestService(t)
			stream, err := f.client.Connect(f.user("alice"))
			if err != nil {
				t.Fatal(err)
			}
			if err = stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: f.roomID, ParticipantId: "alice", UseElapsedTime: true, CommandResults: enabled}}}); err != nil {
				t.Fatal(err)
			}
			first, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			state := first.GetSnapshot()
			if state == nil {
				t.Fatal("snapshot required")
			}
			complete, err := stream.Recv()
			if err != nil || complete.GetRecoveryComplete() == nil {
				t.Fatalf("recovery: %v %v", complete, err)
			}
			send := func(e *pb.ClientEvent) {
				t.Helper()
				e.ClockId = state.ClockId
				e.RoomSessionId = state.RoomSessionId
				if err := stream.Send(e); err != nil {
					t.Fatal(err)
				}
			}
			command := &pb.ClientEvent{RequestId: "permissions", ExpectedStateVersion: state.StateVersion, Payload: &pb.ClientEvent_PermissionChange{PermissionChange: &pb.PermissionChange{CollaborativePlayback: true}}}
			send(command)
			var changed, accepted *pb.ServerEvent
			for changed == nil || (enabled && accepted == nil) {
				event, err := stream.Recv()
				if err != nil {
					t.Fatal(err)
				}
				if event.GetError() != nil {
					t.Fatal(event.GetError())
				}
				if event.GetPermissionChange() != nil {
					changed = event
				}
				if event.GetCommandAccepted() != nil {
					if !enabled {
						t.Fatal("legacy stream received opt-in event")
					}
					accepted = event
				}
			}
			if enabled {
				result := accepted.GetCommandAccepted()
				if accepted.Sequence != 0 || accepted.ClockId != state.ClockId || accepted.RoomSessionId != state.RoomSessionId || result.RequestId != "permissions" || result.ThroughSequence != changed.Sequence || result.StateVersion != changed.StateVersion || accepted.StateVersion != changed.StateVersion {
					t.Fatalf("confirmation not tied to command result: %v / %v", accepted, changed)
				}
			}
			// A valid no-op still needs a confirmation: no shared event is emitted.
			if enabled {
				send(&pb.ClientEvent{RequestId: "no-op", ExpectedStateVersion: changed.StateVersion, Payload: command.Payload})
				noOp := recvEvent(t, stream, func(e *pb.ServerEvent) bool { return e.GetCommandAccepted() != nil })
				if noOp.GetCommandAccepted().RequestId != "no-op" || noOp.GetCommandAccepted().ThroughSequence != changed.Sequence {
					t.Fatal(noOp)
				}
			}
			// Rejections must never also produce a successful confirmation.
			send(&pb.ClientEvent{RequestId: "stale", ExpectedStateVersion: 0, Payload: command.Payload})
			send(&pb.ClientEvent{Payload: &pb.ClientEvent_Heartbeat{Heartbeat: &pb.Heartbeat{ClientUnixNanos: 42}}})
			sawError := false
			for {
				event, err := stream.Recv()
				if err != nil {
					t.Fatal(err)
				}
				if event.GetCommandAccepted() != nil {
					t.Fatal("unexpected success confirmation")
				}
				if rejection := event.GetError(); rejection != nil {
					if rejection.RequestId != "stale" || rejection.Code != "STALE_STATE" {
						t.Fatal(rejection)
					}
					sawError = true
				}
				if event.GetHeartbeat() != nil {
					break
				}
			}
			if !sawError {
				t.Fatal("missing command rejection")
			}
		})
	}
}
