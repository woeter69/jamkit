// swiftfixture checks binary contract interoperability. It is not a server,
// token issuer, or playback provider and carries no production credentials.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

type request struct {
	Operation string `json:"operation"`
	Kind      string `json:"kind"`
	Data      []byte `json:"data"`
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(input io.Reader, output io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(input, 1024*1024+1))
	if err != nil || len(data) > 1024*1024 {
		return errors.New("fixture input limit exceeded")
	}
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		return errors.New("invalid fixture request")
	}
	if req.Operation == "fixture" {
		result := make(map[string][]byte)
		for kind, message := range fixtures() {
			encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
			if err != nil {
				return err
			}
			result[kind] = encoded
		}
		return json.NewEncoder(output).Encode(result)
	}
	if req.Operation != "roundtrip" || len(req.Data) > 64*1024 {
		return errors.New("invalid fixture operation or message size")
	}
	var message proto.Message
	switch req.Kind {
	case "server":
		message = &pb.ServerEvent{}
	case "client":
		message = &pb.ClientEvent{}
	case "identity":
		message = &pb.GetIdentityResponse{}
	case "library":
		message = &pb.GetAccountResponse{}
	default:
		return errors.New("unknown fixture message kind")
	}
	if err := proto.Unmarshal(req.Data, message); err != nil {
		return errors.New("invalid protobuf input")
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string][]byte{"data": encoded})
}

func fixtures() map[string]proto.Message {
	playback := &pb.PlaybackState{ClockId: "go-clock", RoomSessionId: "go-session", Status: pb.PlaybackStatus_PLAYBACK_STATUS_PAUSED, Generation: math.MaxUint64, PositionMillis: 1250, DurationMillis: 30000, Provider: "demo", TrackId: "demo:go", QueueItemId: "q", ReferenceServerElapsedNanos: math.MaxInt64, StateVersion: math.MaxUint64}
	room := &pb.RoomState{RoomId: "go-room", HostId: "go-host", ParticipantIds: []string{"go-host", "guest"}, ClockId: "go-clock", RoomSessionId: "go-session", StateVersion: math.MaxUint64, LastSequence: math.MaxUint64 - 1, Playback: playback, Name: "Café / Jam 🎵", Queue: &pb.QueueState{Items: []*pb.QueueItem{{Id: "q", Provider: "demo", TrackId: "demo:go", AddedBy: "go-host", Votes: 2, DurationMillis: 30000}}}}
	snapshot := &pb.ServerEvent{ClockId: "go-clock", RoomSessionId: "go-session", ServerElapsedNanos: math.MaxInt64, Sequence: room.LastSequence, StateVersion: room.StateVersion, Payload: &pb.ServerEvent_Snapshot{Snapshot: room}}
	snapshot.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 127, protowire.VarintType), 42))
	return map[string]proto.Message{
		"server":   snapshot,
		"boundary": &pb.ServerEvent{ClockId: "go-clock", RoomSessionId: "go-session", ServerElapsedNanos: math.MaxInt64, Payload: &pb.ServerEvent_RecoveryComplete{RecoveryComplete: &pb.RecoveryComplete{ThroughSequence: room.LastSequence, StateVersion: room.StateVersion, PlaybackGeneration: playback.Generation}}},
		"client":   &pb.ClientEvent{ClockId: "go-clock", RoomSessionId: "go-session", RequestId: "go-probe", ExpectedStateVersion: math.MaxUint64, Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ProbeId: math.MaxUint64, ClientSendElapsedNanos: math.MaxInt64}}},
		"identity": &pb.GetIdentityResponse{ParticipantId: "go-host", TokenExpiresUnixMillis: math.MaxInt64},
		"library":  &pb.GetAccountResponse{Account: &pb.Account{Id: "go-account", ParticipantId: "go-host", PreferencesRevision: math.MaxUint64, Preferences: &pb.Preferences{Theme: pb.Theme_THEME_DARK}}},
	}
}
