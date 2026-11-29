package transport

import (
	"appljamkit/backend/internal/auth"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type testService struct {
	ctx            context.Context
	client         pb.JamServiceClient
	roomID, invite string
	service        *Service
	token          string
}

type testAccess struct {
	verifier *auth.Verifier
	token    string
}

func newTestService(t *testing.T, access ...testAccess) *testService {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	service := NewDemoServer(ctx, time.Now, "test-secret")
	token := "test-secret"
	if len(access) > 0 {
		service.verifier = access[0].verifier
		token = access[0].token
	}
	pb.RegisterJamServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f := &testService{ctx: ctx, client: pb.NewJamServiceClient(conn), service: service, token: token}
	room, err := f.client.CreateRoom(f.user("alice"), &pb.CreateRoomRequest{Name: "Lifecycle"})
	if err != nil {
		t.Fatal(err)
	}
	f.roomID, f.invite = room.GetRoomId(), room.GetInviteCode()
	return f
}
func (f *testService) user(id string) context.Context {
	return metadata.NewOutgoingContext(f.ctx, metadata.Pairs("x-demo-user", id, "authorization", "Bearer "+f.token))
}
func (f *testService) connect(t *testing.T, id string) (grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent], *pb.RoomState) {
	t.Helper()
	if id != "alice" {
		if _, err := f.client.JoinRoom(f.user(id), &pb.JoinRoomRequest{InviteCode: f.invite}); err != nil {
			t.Fatal(err)
		}
	}
	stream, err := f.client.Connect(f.user(id))
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: f.roomID, ParticipantId: id}}}); err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if first.GetSnapshot() == nil {
		t.Fatalf("missing snapshot: %v", first)
	}
	return stream, first.GetSnapshot()
}
func recvEvent(t *testing.T, stream grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent], predicate func(*pb.ServerEvent) bool) *pb.ServerEvent {
	t.Helper()
	for {
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if predicate(event) {
			return event
		}
		if event.GetError() != nil {
			t.Fatalf("unexpected error: %v", event.GetError())
		}
	}
}
func TestGRPCPauseSeekResumePermissionsAndTakeover(t *testing.T) {
	f := newTestService(t)
	alice, _ := f.connect(t, "alice")
	bob, state := f.connect(t, "bob")
	send := func(stream grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent], e *pb.ClientEvent) {
		t.Helper()
		if err := stream.Send(e); err != nil {
			t.Fatal(err)
		}
	}
	send(alice, &pb.ClientEvent{RequestId: "play", ExpectedStateVersion: state.GetStateVersion(), Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: "tone"}}})
	prepared := recvEvent(t, alice, func(e *pb.ServerEvent) bool { return e.GetPrepare() != nil })
	gen := prepared.GetPrepare().GetGeneration()
	if gen == 0 {
		t.Fatal("missing generation")
	}
	// A guest cannot pause a host-controlled room.
	send(bob, &pb.ClientEvent{RequestId: "forbidden", ExpectedStateVersion: prepared.GetStateVersion(), Payload: &pb.ClientEvent_Pause{Pause: &pb.PauseRequest{}}})
	denied := recvEvent(t, bob, func(e *pb.ServerEvent) bool { return e.GetError() != nil })
	if denied.GetError().GetCode() != "FORBIDDEN" || denied.GetSequence() != 0 {
		t.Fatalf("private permission error: %v", denied)
	}
	send(alice, &pb.ClientEvent{RequestId: "pause", ExpectedStateVersion: prepared.GetStateVersion(), Payload: &pb.ClientEvent_Pause{Pause: &pb.PauseRequest{}}})
	paused := recvEvent(t, alice, func(e *pb.ServerEvent) bool { return e.GetPlaybackState() != nil })
	if paused.GetPlaybackState().GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_PAUSED || paused.GetPlaybackState().GetGeneration() <= gen {
		t.Fatalf("pause: %v", paused)
	}
	send(alice, &pb.ClientEvent{RequestId: "seek", ExpectedStateVersion: paused.GetStateVersion(), Payload: &pb.ClientEvent_Seek{Seek: &pb.SeekRequest{PositionMillis: 12000}}})
	sought := recvEvent(t, alice, func(e *pb.ServerEvent) bool { return e.GetPlaybackState() != nil })
	if sought.GetPlaybackState().GetPositionMillis() != 12000 {
		t.Fatal(sought)
	}
	send(alice, &pb.ClientEvent{RequestId: "resume", ExpectedStateVersion: sought.GetStateVersion(), Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{}}})
	resumed := recvEvent(t, alice, func(e *pb.ServerEvent) bool { return e.GetPrepare() != nil })
	if resumed.GetPrepare().GetPositionMillis() != 12000 {
		t.Fatal(resumed)
	}
	// Take over while the previous transport is still connected. The snapshot
	// is authoritative and the old handler's deferred leave must be fenced.
	replacement, snapshot := f.connect(t, "alice")
	if snapshot.GetPlayback().GetGeneration() != resumed.GetPrepare().GetGeneration() {
		t.Fatal("takeover lost timeline")
	}
	for {
		_, err := alice.Recv()
		if err != nil {
			if status.Code(err) != codes.Aborted {
				t.Fatalf("takeover status: %v", err)
			}
			break
		}
	}
	state, err := f.client.GetRoomState(f.user("alice"), &pb.GetRoomStateRequest{RoomId: f.roomID})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.GetParticipantIds()) != 2 {
		t.Fatal("old cleanup removed replacement")
	}
	send(replacement, &pb.ClientEvent{RequestId: "mode", ExpectedStateVersion: state.GetStateVersion(), Payload: &pb.ClientEvent_PermissionChange{PermissionChange: &pb.PermissionChange{CollaborativePlayback: true}}})
	mode := recvEvent(t, replacement, func(e *pb.ServerEvent) bool { return e.GetPermissionChange() != nil })
	if !mode.GetPermissionChange().GetCollaborativePlayback() {
		t.Fatal(mode)
	}
	send(replacement, &pb.ClientEvent{RequestId: "remove", ExpectedStateVersion: mode.GetStateVersion(), Payload: &pb.ClientEvent_RemoveParticipant{RemoveParticipant: &pb.RemoveParticipant{ParticipantId: "bob"}}})
	removed := recvEvent(t, replacement, func(e *pb.ServerEvent) bool { return e.GetPresence() != nil && !e.GetPresence().GetJoined() })
	if removed.GetPresence().GetParticipantId() != "bob" {
		t.Fatal(removed)
	}
	// Existing authorization is revoked; a fresh invite join is necessary.
	retry, err := f.client.Connect(f.user("bob"))
	if err != nil {
		t.Fatal(err)
	}
	send(retry, &pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: f.roomID, ParticipantId: "bob"}}})
	if _, err = retry.Recv(); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("removed participant reconnected without join: %v", err)
	}
	send(replacement, &pb.ClientEvent{RequestId: "end", ExpectedStateVersion: removed.GetStateVersion(), Payload: &pb.ClientEvent_EndRoom{EndRoom: &pb.EndRoom{}}})
	recvEvent(t, replacement, func(e *pb.ServerEvent) bool { return e.GetRoomEnded() != nil })
	if _, err := f.client.JoinRoom(f.user("carol"), &pb.JoinRoomRequest{InviteCode: f.invite}); status.Code(err) != codes.NotFound {
		t.Fatalf("ended room invitation: %v", err)
	}
}
func TestPrivateClockAndErrorsDoNotConsumeRoomSequence(t *testing.T) {
	f := newTestService(t)
	stream, state := f.connect(t, "alice")
	for i := int64(1); i <= 3; i++ {
		if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ClientSendUnixNanos: i}}}); err != nil {
			t.Fatal(err)
		}
		e := recvEvent(t, stream, func(e *pb.ServerEvent) bool { return e.GetClockReply() != nil })
		if e.GetSequence() != 0 || e.GetClockReply().GetServerSendUnixNanos() < e.GetClockReply().GetServerReceiveUnixNanos() {
			t.Fatal(e)
		}
	}
	if err := stream.Send(&pb.ClientEvent{RequestId: "queue", ExpectedStateVersion: state.GetStateVersion(), Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "q", Provider: "demo", TrackId: "tone"}}}}); err != nil {
		t.Fatal(err)
	}
	e := recvEvent(t, stream, func(e *pb.ServerEvent) bool { return e.GetQueue() != nil })
	if e.GetSequence() != state.GetLastSequence()+1 {
		t.Fatalf("private responses made sequence gap: %v", e)
	}
}

func TestStreamClosesWhenAccessTokenExpires(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "appljamkit", "client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "appljamkit", "client")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issuer.Issue("alice", time.Now(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	f := newTestService(t, testAccess{verifier, raw})
	stream, _ := f.connect(t, "alice")
	if _, err := stream.Recv(); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expired stream remained authorized: %v", err)
	}
}
func TestFloodingStreamIsRejected(t *testing.T) {
	f := newTestService(t)
	stream, _ := f.connect(t, "alice")
	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		for i := 0; i < 200; i++ {
			if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Ready: false}}}); err != nil {
				return
			}
		}
	}()
	for {
		_, err := stream.Recv()
		if err != nil {
			if status.Code(err) != codes.ResourceExhausted {
				t.Fatalf("flood status: %v", err)
			}
			break
		}
	}
	select {
	case <-sendDone:
	case <-f.ctx.Done():
		t.Fatal("sender did not stop")
	}
}
func TestStreamCapacityIsBounded(t *testing.T) {
	f := newTestService(t)
	// Fill the existing semaphore before any stream starts.
	for i := 0; i < cap(f.service.streamSlots); i++ {
		f.service.streamSlots <- struct{}{}
	}
	stream, err := f.client.Connect(f.user("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Recv(); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("capacity status: %v", err)
	}
}

// A blocked Send must not prevent takeover from terminating the old handler,
// including when the very first snapshot is still blocked by transport flow control.
type blockedSnapshotStream struct {
	grpc.ServerStream
	ctx               context.Context
	hello             *pb.ClientEvent
	started, sendDone chan struct{}
}

func (s *blockedSnapshotStream) Context() context.Context { return s.ctx }
func (s *blockedSnapshotStream) Recv() (*pb.ClientEvent, error) {
	if s.hello != nil {
		hello := s.hello
		s.hello = nil
		return hello, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *blockedSnapshotStream) Send(*pb.ServerEvent) error {
	close(s.started)
	<-s.ctx.Done()
	close(s.sendDone)
	return s.ctx.Err()
}
func TestBlockedSnapshotDoesNotPreventTakeover(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	userCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("x-demo-user", "alice", "authorization", "Bearer secret"))
	service := NewDemoServer(ctx, time.Now, "secret")
	created, err := service.CreateRoom(userCtx, &pb.CreateRoomRequest{Name: "blocked"})
	if err != nil {
		t.Fatal(err)
	}
	streamCtx, stopStream := context.WithCancel(userCtx)
	defer stopStream()
	stream := &blockedSnapshotStream{ctx: streamCtx, hello: &pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.GetRoomId(), ParticipantId: "alice"}}}, started: make(chan struct{}), sendDone: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- service.Connect(stream) }()
	select {
	case <-stream.started:
	case <-ctx.Done():
		t.Fatal("initial snapshot not attempted")
	}
	service.mu.Lock()
	r := service.rooms[created.GetRoomId()]
	service.mu.Unlock()
	if _, _, _, err := r.Attach(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if status.Code(err) != codes.Aborted {
			t.Fatalf("takeover: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("blocked snapshot pinned old handler")
	}
	// gRPC cancels the stream after the handler returns; emulate that lifecycle.
	stopStream()
	select {
	case <-stream.sendDone:
	case <-ctx.Done():
		t.Fatal("writer did not stop")
	}
}
