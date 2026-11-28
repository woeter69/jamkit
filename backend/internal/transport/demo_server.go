package transport

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/room"
	"appljamkit/backend/internal/syncengine"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Service owns active rooms and serves typed gRPC commands. The demo
// constructor uses a shared token; the authenticated constructor verifies JWTs.
type Service struct {
	pb.UnimplementedJamServiceServer
	mu         sync.Mutex
	rooms      map[string]*room.Room
	invites    map[string]inviteRecord
	allowed    map[string]map[string]bool
	ctx        context.Context
	clock      func() time.Time
	token      string
	verifier   *auth.Verifier
	roomConfig room.Config
}

type inviteRecord struct {
	roomID  string
	expires time.Time
}

func NewDemoServer(ctx context.Context, now func() time.Time, token string) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{ctx: ctx, rooms: make(map[string]*room.Room), invites: make(map[string]inviteRecord), allowed: make(map[string]map[string]bool), clock: now, token: token, roomConfig: room.Config{Now: now}}
}

func NewAuthenticatedServer(ctx context.Context, now func() time.Time, verifier *auth.Verifier) (*Service, error) {
	if verifier == nil {
		return nil, errors.New("token verifier required")
	}
	s := NewDemoServer(ctx, now, "")
	s.verifier = verifier
	return s, nil
}

func (s *Service) identity(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if s.verifier != nil {
		if !ok || len(md.Get("authorization")) != 1 {
			return "", status.Error(codes.Unauthenticated, "access token required")
		}
		const prefix = "Bearer "
		value := md.Get("authorization")[0]
		if !strings.HasPrefix(value, prefix) {
			return "", status.Error(codes.Unauthenticated, "access token required")
		}
		identity, err := s.verifier.Verify(strings.TrimPrefix(value, prefix), s.clock())
		if err != nil {
			return "", status.Error(codes.Unauthenticated, "invalid access token")
		}
		return identity.UserID, nil
	}
	if !ok || len(md.Get("x-demo-user")) != 1 || md.Get("x-demo-user")[0] == "" || len(md.Get("authorization")) != 1 || s.token == "" || subtle.ConstantTimeCompare([]byte(md.Get("authorization")[0]), []byte("Bearer "+s.token)) != 1 {
		return "", status.Error(codes.Unauthenticated, "demo identity required")
	}
	return md.Get("x-demo-user")[0], nil
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *Service) CreateRoom(ctx context.Context, req *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	user, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetName() == "" || len(req.GetName()) > 160 {
		return nil, status.Error(codes.InvalidArgument, "room name must be 1-160 characters")
	}
	id, err := randomID()
	if err != nil {
		return nil, status.Error(codes.Internal, "room ID generation failed")
	}
	invite, err := randomID()
	if err != nil {
		return nil, status.Error(codes.Internal, "invite generation failed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rooms) >= 128 {
		return nil, status.Error(codes.ResourceExhausted, "room capacity reached")
	}
	config := s.roomConfig
	config.CollaborativePlayback = req.GetCollaborativePlayback()
	r, err := room.New(s.ctx, id, user, config)
	if err != nil {
		return nil, status.Error(codes.Internal, "room creation failed")
	}
	s.rooms[id] = r
	s.invites[invite] = inviteRecord{roomID: id, expires: s.clock().Add(time.Hour)}
	s.allowed[id] = map[string]bool{user: true}
	go func() {
		<-r.Done()
		s.mu.Lock()
		delete(s.rooms, id)
		delete(s.invites, invite)
		delete(s.allowed, id)
		s.mu.Unlock()
	}()
	return &pb.CreateRoomResponse{RoomId: id, InviteCode: invite, InviteExpiresUnixNanos: s.clock().Add(time.Hour).UnixNano()}, nil
}

func (s *Service) JoinRoom(ctx context.Context, req *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	user, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	record, ok := s.invites[req.GetInviteCode()]
	if ok && s.clock().Before(record.expires) {
		s.allowed[record.roomID][user] = true
	} else {
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		return nil, status.Error(codes.NotFound, "invite not found")
	}
	return &pb.JoinRoomResponse{RoomId: record.roomID, ParticipantId: user}, nil
}

func (s *Service) GetRoomState(ctx context.Context, req *pb.GetRoomStateRequest) (*pb.RoomState, error) {
	user, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	r := s.rooms[req.GetRoomId()]
	s.mu.Unlock()
	if r == nil {
		return nil, status.Error(codes.NotFound, "room not found")
	}
	snap, err := r.State(ctx)
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	member := false
	for _, id := range snap.Participants {
		if id == user {
			member = true
		}
	}
	if !member {
		return nil, status.Error(codes.PermissionDenied, "join room stream first")
	}
	return encodeState(snap), nil
}

func encodeState(s room.Snapshot) *pb.RoomState {
	return &pb.RoomState{RoomId: s.ID, HostId: s.HostID, ParticipantIds: s.Participants, StateVersion: s.Version, LastSequence: s.Sequence, Queue: encodeQueue(s.Queue), CollaborativePlayback: s.CollaborativePlayback, Playback: encodePlayback(s.Playback), LastActivityUnixNanos: unixNanos(s.LastActivity)}
}

func encodePlayback(s playback.State) *pb.PlaybackState {
	return &pb.PlaybackState{TrackId: s.TrackID, PositionMillis: s.Position.Milliseconds(), Status: pb.PlaybackStatus(s.Status + 1), ReferenceServerUnixNanos: unixNanos(s.ReferenceServerTime), ScheduledStartUnixNanos: unixNanos(s.ScheduledStartTime), StateVersion: s.Version}
}

func encodeQueue(items []queue.Item) *pb.QueueState {
	out := &pb.QueueState{Items: make([]*pb.QueueItem, 0, len(items))}
	for _, item := range items {
		out.Items = append(out.Items, &pb.QueueItem{Id: item.ID, Provider: item.Provider, TrackId: item.TrackID, AddedBy: item.AddedBy, Votes: item.Votes})
	}
	return out
}

func decodeQueue(m *pb.QueueMutation) (queue.Mutation, error) {
	if m == nil {
		return queue.Mutation{}, queue.ErrInvalid
	}
	var action queue.Action
	switch m.GetAction() {
	case pb.QueueMutation_ACTION_ADD:
		action = queue.Add
	case pb.QueueMutation_ACTION_REMOVE:
		action = queue.Remove
	case pb.QueueMutation_ACTION_MOVE:
		action = queue.Move
	case pb.QueueMutation_ACTION_VOTE:
		action = queue.Vote
	default:
		return queue.Mutation{}, queue.ErrInvalid
	}
	item := m.GetItem()
	return queue.Mutation{Action: action, Item: queue.Item{ID: item.GetId(), Provider: item.GetProvider(), TrackID: item.GetTrackId()}, ItemID: m.GetItemId(), Position: int(m.GetPosition())}, nil
}

func unixNanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func (s *Service) Connect(stream grpc.BidiStreamingServer[pb.ClientEvent, pb.ServerEvent]) error {
	user, err := s.identity(stream.Context())
	if err != nil {
		return err
	}
	hello, err := stream.Recv()
	if err != nil {
		return err
	}
	if hello.GetHello() == nil || hello.GetHello().GetParticipantId() != user {
		return status.Error(codes.InvalidArgument, "first event must identify participant")
	}
	s.mu.Lock()
	r := s.rooms[hello.GetHello().GetRoomId()]
	allowed := s.allowed[hello.GetHello().GetRoomId()][user]
	s.mu.Unlock()
	if r == nil {
		return status.Error(codes.NotFound, "room not found")
	}
	if !allowed {
		return status.Error(codes.PermissionDenied, "join invitation required")
	}
	events, snap, err := r.Join(stream.Context(), user)
	if err != nil {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	defer r.Leave(context.Background(), user)
	if err := stream.Send(&pb.ServerEvent{Sequence: snap.Sequence, StateVersion: snap.Version, ServerUnixNanos: s.clock().UnixNano(), Payload: &pb.ServerEvent_Snapshot{Snapshot: encodeState(snap)}}); err != nil {
		return err
	}
	// One goroutine alone writes to the stream. Actor events have a separate
	// bounded queue, so a slow stream cannot stall the room goroutine.
	responses := make(chan *pb.ServerEvent, 16)
	writeDone := make(chan error, 1)
	go func() {
		for {
			select {
			case e, ok := <-events:
				if !ok {
					writeDone <- status.Error(codes.ResourceExhausted, "slow client disconnected")
					return
				}
				if e.Sequence <= snap.Sequence {
					continue
				}
				if err := stream.Send(encodeEvent(e, s.clock())); err != nil {
					writeDone <- err
					return
				}
			case reply := <-responses:
				if err := stream.Send(reply); err != nil {
					writeDone <- err
					return
				}
			case <-stream.Context().Done():
				writeDone <- stream.Context().Err()
				return
			}
		}
	}()
	recvDone := make(chan error, 1)
	go func() {
		for {
			e, err := stream.Recv()
			if err != nil {
				recvDone <- err
				return
			}
			var actionErr error
			switch payload := e.Payload.(type) {
			case *pb.ClientEvent_Play:
				_, actionErr = r.Start(stream.Context(), user, payload.Play.GetTrackId(), e.GetRequestId(), e.GetExpectedStateVersion())
			case *pb.ClientEvent_Readiness:
				if payload.Readiness.GetReady() {
					_, actionErr = r.Ready(stream.Context(), user, payload.Readiness.GetGeneration())
				}
			case *pb.ClientEvent_Queue:
				var mutation queue.Mutation
				mutation, actionErr = decodeQueue(payload.Queue)
				if actionErr == nil {
					_, actionErr = r.MutateQueue(stream.Context(), user, e.GetRequestId(), e.GetExpectedStateVersion(), mutation)
				}
			case *pb.ClientEvent_Drift:
				var assessment syncengine.Assessment
				assessment, actionErr = r.ReportDrift(stream.Context(), user, payload.Drift.GetPlaybackStateVersion(), payload.Drift.GetReportedPositionMillis(), payload.Drift.GetClockUncertaintyNanos(), payload.Drift.GetCanSeek())
				if actionErr == nil {
					reply := &pb.ServerEvent{Payload: &pb.ServerEvent_DriftAssessment{DriftAssessment: &pb.DriftAssessment{DriftMillis: assessment.Drift.Milliseconds(), ExpectedPositionMillis: assessment.ExpectedPosition.Milliseconds(), Action: pb.DriftAction(assessment.Action + 1), CorrectionCount: assessment.CorrectionCount}}}
					select {
					case responses <- reply:
					default:
						recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
						return
					}
				}
			case *pb.ClientEvent_ClockProbe:
				t2 := s.clock().UnixNano()
				reply := &pb.ServerEvent{ServerUnixNanos: s.clock().UnixNano(), Payload: &pb.ServerEvent_ClockReply{ClockReply: &pb.ClockReply{ClientSendUnixNanos: payload.ClockProbe.GetClientSendUnixNanos(), ServerReceiveUnixNanos: t2, ServerSendUnixNanos: s.clock().UnixNano()}}}
				select {
				case responses <- reply:
				default:
					recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
					return
				}
			case *pb.ClientEvent_Leave:
				recvDone <- nil
				return
			default:
				actionErr = errors.New("unsupported demo event")
			}
			if actionErr != nil {
				reply := &pb.ServerEvent{Payload: &pb.ServerEvent_Error{Error: &pb.RoomError{Code: "COMMAND_REJECTED", Message: actionErr.Error(), RequestId: e.GetRequestId()}}}
				select {
				case responses <- reply:
				default:
					recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
					return
				}
			}
		}
	}()
	select {
	case err := <-writeDone:
		return err
	case err := <-recvDone:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case <-stream.Context().Done():
		return stream.Context().Err()
	}
}

func encodeEvent(e room.Event, now time.Time) *pb.ServerEvent {
	out := &pb.ServerEvent{Sequence: e.Sequence, StateVersion: e.Version, ServerUnixNanos: now.UnixNano()}
	switch e.Kind {
	case room.Joined:
		out.Payload = &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: e.Participant, Joined: true}}
	case room.Left:
		out.Payload = &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: e.Participant, Joined: false}}
	case room.Prepare:
		out.Payload = &pb.ServerEvent_Prepare{Prepare: &pb.TrackPrepare{TrackId: e.TrackID, Generation: e.Version}}
	case room.Scheduled:
		out.Payload = &pb.ServerEvent_Schedule{Schedule: &pb.PlaybackSchedule{Generation: e.Version, State: &pb.PlaybackState{TrackId: e.TrackID, Status: pb.PlaybackStatus_PLAYBACK_STATUS_SCHEDULED, ReferenceServerUnixNanos: e.Start.UnixNano(), ScheduledStartUnixNanos: e.Start.UnixNano(), StateVersion: e.Version}}}
	case room.HostChanged:
		out.Payload = &pb.ServerEvent_HostTransfer{HostTransfer: &pb.HostTransfer{NewHostId: e.Participant}}
	case room.QueueChanged:
		out.Payload = &pb.ServerEvent_Queue{Queue: encodeQueue(e.Queue)}
	case room.PlaybackUpdated:
		out.Payload = &pb.ServerEvent_PlaybackState{PlaybackState: encodePlayback(e.Playback)}
	}
	return out
}
