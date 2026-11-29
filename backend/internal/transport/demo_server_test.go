package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/clock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestThreeGRPCStreamsSchedule(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	fixed := time.Unix(1_700_000_000, 0)
	service := NewDemoServer(ctx, func() time.Time { return fixed }, "test-only-secret")
	controlled, clockErr := clock.NewTimelineSource(fixed, func() time.Duration { return 0 })
	if clockErr != nil {
		t.Fatal(clockErr)
	}
	service.timeline = controlled
	service.roomConfig.Now = controlled.Time
	pb.RegisterJamServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb.NewJamServiceClient(conn)
	userContext := func(id string) context.Context {
		return metadata.NewOutgoingContext(ctx, metadata.Pairs("x-demo-user", id, "authorization", "Bearer test-only-secret"))
	}
	created, err := client.CreateRoom(userContext("alice"), &pb.CreateRoomRequest{Name: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	type peer struct {
		id     string
		stream grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent]
	}
	var peers []peer
	for _, id := range []string{"alice", "bob", "carol"} {
		if id != "alice" {
			joined, err := client.JoinRoom(userContext(id), &pb.JoinRoomRequest{InviteCode: created.InviteCode})
			if err != nil || joined.GetRoomId() != created.RoomId {
				t.Fatalf("join %s: %v", id, err)
			}
		}
		stream, err := client.Connect(userContext(id))
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: id}}}); err != nil {
			t.Fatal(err)
		}
		peers = append(peers, peer{id, stream})
	}
	var state *pb.RoomState
	for {
		state, err = client.GetRoomState(userContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
		if err == nil && len(state.ParticipantIds) == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("participants did not connect")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if err := peers[1].stream.Send(&pb.ClientEvent{RequestId: "queue-add-1", ExpectedStateVersion: state.StateVersion, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "item-1", Provider: "demo", TrackId: "tone-A"}}}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range peers {
		for {
			e, err := p.stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if e.GetError() != nil {
				t.Fatalf("%s queue: %s", p.id, e.GetError().Message)
			}
			if e.GetQueue() != nil {
				items := e.GetQueue().GetItems()
				if len(items) != 1 || items[0].GetAddedBy() != "bob" {
					t.Fatalf("%s queue event: %+v", p.id, items)
				}
				break
			}
		}
	}
	state, err = client.GetRoomState(userContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
	if err != nil {
		t.Fatal(err)
	}
	if err := peers[0].stream.Send(&pb.ClientEvent{RequestId: "start-1", ExpectedStateVersion: state.StateVersion, Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: "demo:tone-A"}}}); err != nil {
		t.Fatal(err)
	}
	var prepareVersion uint64
	for _, p := range peers {
		for {
			e, err := p.stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if e.GetError() != nil {
				t.Fatalf("%s: %s", p.id, e.GetError().Message)
			}
			if e.GetPrepare() != nil {
				prepareVersion = e.GetPrepare().Generation
				break
			}
		}
	}
	for _, p := range peers {
		if err := p.stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: prepareVersion, Ready: true}}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range peers {
		for {
			e, err := p.stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if e.GetError() != nil {
				t.Fatalf("%s: %s", p.id, e.GetError().Message)
			}
			if e.GetSchedule() != nil {
				if got := e.GetSchedule().GetState().GetScheduledStartUnixNanos(); got != fixed.Add(500*time.Millisecond).UnixNano() {
					t.Fatalf("%s schedule %d", p.id, got)
				}
				break
			}
		}
	}
	var playingVersion uint64
	for {
		e, err := peers[0].stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if e.GetPlaybackState() != nil && e.GetPlaybackState().GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING {
			playingVersion = e.GetPlaybackState().GetStateVersion()
			break
		}
	}
	if err := peers[0].stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Drift{Drift: &pb.DriftReport{PlaybackStateVersion: playingVersion, ReportedPositionMillis: 600, CanSeek: true}}}); err != nil {
		t.Fatal(err)
	}
	for {
		e, err := peers[0].stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if a := e.GetDriftAssessment(); a != nil {
			if a.GetAction() != pb.DriftAction_DRIFT_ACTION_SUGGEST_SEEK || a.GetDriftMillis() != 600 {
				t.Fatalf("drift response: %+v", a)
			}
			break
		}
	}
	if err := peers[2].stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	for {
		state, err = client.GetRoomState(userContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
		if err == nil && len(state.GetParticipantIds()) == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("disconnect not observed")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	reconnected, err := client.Connect(userContext("carol"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reconnected.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: "carol", LastSeenSequence: state.LastSequence}}}); err != nil {
		t.Fatal(err)
	}
	first, err := reconnected.Recv()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := first.GetSnapshot()
	if snapshot == nil || len(snapshot.GetParticipantIds()) != 3 || len(snapshot.GetQueue().GetItems()) != 1 || (snapshot.GetPlayback().GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_SCHEDULED && snapshot.GetPlayback().GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING) || snapshot.GetPlayback().GetScheduledStartUnixNanos() != fixed.Add(500*time.Millisecond).UnixNano() {
		t.Fatalf("reconnect snapshot: %+v", snapshot)
	}
}

func TestExpiredRoomRemovedFromRegistry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewDemoServer(ctx, time.Now, "test-only-secret")
	s.roomConfig.IdleTimeout = 10 * time.Millisecond
	userCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("x-demo-user", "alice", "authorization", "Bearer test-only-secret"))
	created, err := s.CreateRoom(userCtx, &pb.CreateRoomRequest{Name: "expire"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Second)
	for {
		s.mu.Lock()
		_, present := s.rooms[created.RoomId]
		s.mu.Unlock()
		if !present {
			break
		}
		select {
		case <-deadline:
			t.Fatal("room registry retained expired actor")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if _, err := s.JoinRoom(userCtx, &pb.JoinRoomRequest{InviteCode: created.InviteCode}); status.Code(err) != codes.NotFound {
		t.Fatalf("expired invite: %v", err)
	}
}

func TestAuthenticatedIdentityIgnoresClaimedUserHeader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	s, err := NewAuthenticatedServer(ctx, func() time.Time { return now }, verifier)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issuer.Issue("verified-user", now, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	validCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+raw, "x-demo-user", "forged-user"))
	created, err := s.CreateRoom(validCtx, &pb.CreateRoomRequest{Name: "identity"})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r := s.rooms[created.RoomId]
	s.mu.Unlock()
	snapshot, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.HostID != "verified-user" {
		t.Fatalf("host from forged header: %s", snapshot.HostID)
	}
	invalidCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer invalid", "x-demo-user", "verified-user"))
	if _, err := s.CreateRoom(invalidCtx, &pb.CreateRoomRequest{Name: "forged"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("forged access: %v", err)
	}
}
