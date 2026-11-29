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
	"appljamkit/backend/internal/clock"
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
	mu          sync.Mutex
	rooms       map[string]*room.Room
	invites     map[string]inviteRecord
	allowed     map[string]map[string]bool
	ctx         context.Context
	clock       func() time.Time
	timeline    *clock.Timeline
	token       string
	verifier    *auth.Verifier
	roomConfig  room.Config
	streamSlots chan struct{}
	opens       map[openKey]openRecord
}

type inviteRecord struct {
	roomID  string
	expires time.Time
}

func newService(ctx context.Context, now func() time.Time, token string) (*Service, error) {
	if now == nil {
		now = time.Now
	}
	timeline, err := clock.NewTimeline(now)
	if err != nil {
		return nil, err
	}
	return &Service{ctx: ctx, rooms: make(map[string]*room.Room), invites: make(map[string]inviteRecord), allowed: make(map[string]map[string]bool), clock: now, timeline: timeline, token: token, roomConfig: room.Config{Now: timeline.Time}, streamSlots: make(chan struct{}, 512), opens: make(map[openKey]openRecord)}, nil
}
func NewDemoServer(ctx context.Context, now func() time.Time, token string) *Service {
	service, err := newService(ctx, now, token)
	if err != nil {
		panic("cannot initialize demo clock: " + err.Error())
	}
	return service
}
func NewAuthenticatedServer(ctx context.Context, now func() time.Time, verifier *auth.Verifier) (*Service, error) {
	if verifier == nil {
		return nil, errors.New("token verifier required")
	}
	service, err := newService(ctx, now, "")
	if err != nil {
		return nil, err
	}
	service.verifier = verifier
	return service, nil
}

func (s *Service) identity(ctx context.Context) (string, error) {
	user, _, err := s.access(ctx)
	return user, err
}

func (s *Service) access(ctx context.Context) (string, time.Time, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if s.verifier != nil {
		if !ok || len(md.Get("authorization")) != 1 {
			return "", time.Time{}, status.Error(codes.Unauthenticated, "access token required")
		}
		const prefix = "Bearer "
		value := md.Get("authorization")[0]
		if !strings.HasPrefix(value, prefix) {
			return "", time.Time{}, status.Error(codes.Unauthenticated, "access token required")
		}
		identity, err := s.verifier.Verify(strings.TrimPrefix(value, prefix), s.clock())
		if err != nil {
			return "", time.Time{}, status.Error(codes.Unauthenticated, "invalid access token")
		}
		return identity.UserID, identity.ExpiresAt, nil
	}
	if !ok || len(md.Get("x-demo-user")) != 1 || md.Get("x-demo-user")[0] == "" || len(md.Get("authorization")) != 1 || s.token == "" || subtle.ConstantTimeCompare([]byte(md.Get("authorization")[0]), []byte("Bearer "+s.token)) != 1 {
		return "", time.Time{}, status.Error(codes.Unauthenticated, "demo identity required")
	}
	return md.Get("x-demo-user")[0], time.Time{}, nil
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// GetIdentity exposes only the already verified subject and token deadline. It does not provision an account.
func (s *Service) GetIdentity(ctx context.Context, _ *pb.GetIdentityRequest) (*pb.GetIdentityResponse, error) {
	user, expiry, err := s.access(ctx)
	if err != nil {
		return nil, err
	}
	var expiresMillis int64
	if !expiry.IsZero() {
		expiresMillis = expiry.UnixMilli()
	}
	return &pb.GetIdentityResponse{ParticipantId: user, TokenExpiresUnixMillis: expiresMillis}, nil
}

func (s *Service) CreateRoom(ctx context.Context, req *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	user, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetName() == "" || len(req.GetName()) > 160 {
		return nil, status.Error(codes.InvalidArgument, "room name must be 1-160 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createRoomLocked(user, req)
}

// createRoomLocked runs only while the registry mutex is held.
func (s *Service) createRoomLocked(user string, req *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	if s.ctx.Err() != nil {
		return nil, status.Error(codes.Unavailable, "server stopping")
	}
	id, err := randomID()
	if err != nil {
		return nil, status.Error(codes.Internal, "room ID generation failed")
	}
	invite, err := randomID()
	if err != nil {
		return nil, status.Error(codes.Internal, "invite generation failed")
	}
	if len(s.rooms) >= 128 {
		return nil, status.Error(codes.ResourceExhausted, "room capacity reached")
	}
	config := s.roomConfig
	config.CollaborativePlayback = req.GetCollaborativePlayback()
	config.Name = req.GetName()
	r, err := room.New(s.ctx, id, user, config)
	if err != nil {
		return nil, status.Error(codes.Internal, "room creation failed")
	}
	s.rooms[id] = r
	expires := s.clock().Add(time.Hour)
	s.invites[invite] = inviteRecord{roomID: id, expires: expires}
	s.allowed[id] = map[string]bool{user: true}
	go func() {
		<-r.Done()
		s.mu.Lock()
		delete(s.rooms, id)
		delete(s.invites, invite)
		delete(s.allowed, id)
		s.mu.Unlock()
	}()
	return &pb.CreateRoomResponse{RoomId: id, InviteCode: invite, InviteExpiresUnixNanos: expires.UnixNano()}, nil
}

func (s *Service) JoinRoom(ctx context.Context, req *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	user, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	record, ok := s.invites[req.GetInviteCode()]
	if ok && s.clock().Before(record.expires) {
		r := s.rooms[record.roomID]
		if r == nil {
			ok = false
		} else {
			select {
			case <-r.Done():
				ok = false
			default:
			}
		}
		if ok {
			if !s.allowed[record.roomID][user] && len(s.allowed[record.roomID]) >= 128 {
				s.mu.Unlock()
				return nil, status.Error(codes.ResourceExhausted, "room admission capacity reached")
			}
			s.allowed[record.roomID][user] = true
		}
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
	return s.encodeState(snap), nil
}

func (s *Service) encodeState(snapshot room.Snapshot) *pb.RoomState {
	return &pb.RoomState{Name: snapshot.Name, RoomId: snapshot.ID, HostId: snapshot.HostID, ParticipantIds: snapshot.Participants, StateVersion: snapshot.Version, LastSequence: snapshot.Sequence, Queue: encodeQueue(snapshot.Queue), CollaborativePlayback: snapshot.CollaborativePlayback, Playback: s.encodePlayback(snapshot.Playback, snapshot.SessionID), LastActivityUnixNanos: s.legacyTime(snapshot.LastActivity), ClockId: s.timeline.ID(), RoomSessionId: snapshot.SessionID, ServerElapsedNanos: s.timeline.Now(), LastActivityElapsedNanos: elapsedTime(snapshot.LastActivity)}
}
func (s *Service) legacyTime(instant time.Time) int64 {
	if instant.IsZero() {
		return 0
	}
	return s.timeline.LegacyNanos(instant.UnixNano())
}
func (s *Service) encodePlayback(state playback.State, sessionID string) *pb.PlaybackState {
	status := pb.PlaybackStatus(state.Status + 1)
	if state.Status == playback.Ended {
		status = pb.PlaybackStatus_PLAYBACK_STATUS_ENDED
	}
	return &pb.PlaybackState{QueueItemId: state.QueueItemID, Provider: state.Provider, DurationMillis: state.Duration.Milliseconds(), AutoAdvance: state.AutoAdvance, CompletionReason: state.CompletionReason, TrackId: state.TrackID, PositionMillis: state.Position.Milliseconds(), Status: status, ReferenceServerUnixNanos: s.legacyTime(state.ReferenceServerTime), ScheduledStartUnixNanos: s.legacyTime(state.ScheduledStartTime), StateVersion: state.Version, Generation: state.Generation, PreparationFailure: state.PreparationFailure, ReferenceServerElapsedNanos: elapsedTime(state.ReferenceServerTime), ScheduledStartElapsedNanos: elapsedTime(state.ScheduledStartTime), ClockId: s.timeline.ID(), RoomSessionId: sessionID}
}
func elapsedTime(instant time.Time) int64 {
	if instant.IsZero() {
		return 0
	}
	return instant.UnixNano()
}
func (s *Service) tag(event *pb.ServerEvent, sessionID string) *pb.ServerEvent {
	event.ClockId = s.timeline.ID()
	event.RoomSessionId = sessionID
	event.ServerElapsedNanos = s.timeline.Now()
	event.ServerUnixNanos = s.clock().UnixNano()
	return event
}

func encodeQueue(items []queue.Item) *pb.QueueState {
	out := &pb.QueueState{Items: make([]*pb.QueueItem, 0, len(items))}
	for _, item := range items {
		out.Items = append(out.Items, &pb.QueueItem{Id: item.ID, Provider: item.Provider, TrackId: item.TrackID, AddedBy: item.AddedBy, Votes: item.Votes, DurationMillis: item.DurationMillis})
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
	return queue.Mutation{Action: action, Item: queue.Item{ID: item.GetId(), Provider: item.GetProvider(), TrackID: item.GetTrackId(), DurationMillis: item.GetDurationMillis()}, ItemID: m.GetItemId(), Position: int(m.GetPosition())}, nil
}

func (s *Service) Connect(stream grpc.BidiStreamingServer[pb.ClientEvent, pb.ServerEvent]) error {
	select {
	case s.streamSlots <- struct{}{}:
		defer func() { <-s.streamSlots }()
	default:
		return status.Error(codes.ResourceExhausted, "stream capacity reached")
	}
	user, expires, err := s.access(stream.Context())
	if err != nil {
		return err
	}
	var expiry <-chan time.Time
	if !expires.IsZero() {
		timer := time.NewTimer(expires.Sub(s.clock()))
		defer timer.Stop()
		expiry = timer.C
	}
	type firstEvent struct {
		event *pb.ClientEvent
		err   error
	}
	first := make(chan firstEvent, 1)
	go func() { event, err := stream.Recv(); first <- firstEvent{event, err} }()
	helloDeadline := time.NewTimer(5 * time.Second)
	defer helloDeadline.Stop()
	var hello *pb.ClientEvent
	select {
	case result := <-first:
		if result.err != nil {
			return result.err
		}
		hello = result.event
	case <-helloDeadline.C:
		return status.Error(codes.DeadlineExceeded, "connection hello timeout")
	case <-expiry:
		return status.Error(codes.Unauthenticated, "access token expired")
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-s.ctx.Done():
		return status.Error(codes.Unavailable, "server stopping")
	}
	if hello.GetHello() == nil || hello.GetHello().GetParticipantId() != user {
		return status.Error(codes.InvalidArgument, "first event must identify participant")
	}

	s.mu.Lock()
	r := s.rooms[hello.GetHello().GetRoomId()]
	allowed := s.allowed[hello.GetHello().GetRoomId()][user]
	if r == nil {
		s.mu.Unlock()
		return status.Error(codes.NotFound, "room not found")
	}
	if !allowed {
		s.mu.Unlock()
		return status.Error(codes.PermissionDenied, "join invitation required")
	}
	session, events, snap, err := r.Attach(stream.Context(), user)
	s.mu.Unlock()
	if err != nil {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	defer session.Leave(context.Background())
	// One goroutine alone writes to the stream. Actor events have a separate
	// bounded queue, so a slow stream cannot stall the room goroutine.
	responses := make(chan *pb.ServerEvent, 16)
	writeDone := make(chan error, 1)
	go func() {
		if err := stream.Send(s.tag(&pb.ServerEvent{Sequence: snap.Sequence, StateVersion: snap.Version, Payload: &pb.ServerEvent_Snapshot{Snapshot: s.encodeState(snap)}}, snap.SessionID)); err != nil {
			writeDone <- err
			return
		}
		if hello.GetHello().GetUseElapsedTime() {
			complete := &pb.ServerEvent{Payload: &pb.ServerEvent_RecoveryComplete{RecoveryComplete: &pb.RecoveryComplete{ThroughSequence: snap.Sequence, StateVersion: snap.Version, PlaybackGeneration: snap.Playback.Generation}}}
			if err := stream.Send(s.tag(complete, snap.SessionID)); err != nil {
				writeDone <- err
				return
			}
		}
		for {
			select {
			case e, ok := <-events:
				if !ok {
					writeDone <- disconnectError(session.Err())
					return
				}
				if e.Sequence <= snap.Sequence {
					continue
				}
				if err := stream.Send(s.encodeEvent(e)); err != nil {
					writeDone <- err
					return
				}
				if e.Kind == room.RoomEnded {
					writeDone <- nil
					return
				}
			case reply := <-responses:
				if clockReply := reply.GetClockReply(); clockReply != nil {
					clockReply.ServerSendElapsedNanos = s.timeline.Now()
					clockReply.ServerSendUnixNanos = s.timeline.LegacyNanos(clockReply.ServerSendElapsedNanos)
				}
				if err := stream.Send(s.tag(reply, snap.SessionID)); err != nil {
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
		budget := 64.0
		lastRefill := time.Now()
		for {
			e, err := stream.Recv()
			if err != nil {
				recvDone <- err
				return
			}
			now := time.Now()
			budget += now.Sub(lastRefill).Seconds() * 32
			lastRefill = now
			if budget > 64 {
				budget = 64
			}
			if budget < 1 {
				recvDone <- status.Error(codes.ResourceExhausted, "event rate exceeded")
				return
			}
			budget--
			if hello.GetHello().GetUseElapsedTime() && (e.GetClockId() != s.timeline.ID() || e.GetRoomSessionId() != snap.SessionID) {
				recvDone <- status.Error(codes.FailedPrecondition, "clock or room session changed")
				return
			}
			var actionErr error
			var accepted room.Snapshot
			confirm := false
			switch payload := e.Payload.(type) {
			case *pb.ClientEvent_Play:
				confirm = true
				switch {
				case payload.Play.GetQueueItemId() != "" && payload.Play.GetTrackId() == "":
					accepted, actionErr = session.SelectQueue(stream.Context(), payload.Play.GetQueueItemId(), e.GetRequestId(), e.GetExpectedStateVersion(), payload.Play.GetAutoAdvance())
				case payload.Play.GetQueueItemId() != "" || payload.Play.GetAutoAdvance():
					actionErr = room.ErrInvalidCommand
				default:
					accepted, actionErr = session.Start(stream.Context(), payload.Play.GetTrackId(), e.GetRequestId(), e.GetExpectedStateVersion())
				}
			case *pb.ClientEvent_Readiness:
				if payload.Readiness.GetReady() {
					_, actionErr = session.Ready(stream.Context(), payload.Readiness.GetGeneration())
				}
			case *pb.ClientEvent_Queue:
				confirm = true
				var mutation queue.Mutation
				mutation, actionErr = decodeQueue(payload.Queue)
				if actionErr == nil {
					accepted, actionErr = session.MutateQueue(stream.Context(), e.GetRequestId(), e.GetExpectedStateVersion(), mutation)
				}
			case *pb.ClientEvent_Drift:
				var assessment syncengine.Assessment
				if hello.GetHello().GetUseElapsedTime() {
					assessment, actionErr = session.ReportDriftAt(stream.Context(), payload.Drift.GetPlaybackStateVersion(), payload.Drift.GetReportedPositionMillis(), payload.Drift.GetClockUncertaintyNanos(), payload.Drift.GetCanSeek(), time.Unix(0, payload.Drift.GetObservedServerElapsedNanos()))
				} else {
					assessment, actionErr = session.ReportDrift(stream.Context(), payload.Drift.GetPlaybackStateVersion(), payload.Drift.GetReportedPositionMillis(), payload.Drift.GetClockUncertaintyNanos(), payload.Drift.GetCanSeek())
				}
				if actionErr == nil {
					reply := &pb.ServerEvent{Payload: &pb.ServerEvent_DriftAssessment{DriftAssessment: &pb.DriftAssessment{DriftMillis: assessment.Drift.Milliseconds(), ExpectedPositionMillis: assessment.ExpectedPosition.Milliseconds(), Action: pb.DriftAction(assessment.Action + 1), CorrectionCount: assessment.CorrectionCount, PlaybackStateVersion: payload.Drift.GetPlaybackStateVersion(), ObservedServerElapsedNanos: payload.Drift.GetObservedServerElapsedNanos()}}}
					select {
					case responses <- reply:
					default:
						recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
						return
					}
				}
			case *pb.ClientEvent_ClockProbe:
				probe := payload.ClockProbe
				if hello.GetHello().GetUseElapsedTime() && probe.GetProbeId() == 0 {
					actionErr = clock.ErrProbe
					break
				}
				t2 := s.timeline.Now()
				reply := &pb.ServerEvent{Payload: &pb.ServerEvent_ClockReply{ClockReply: &pb.ClockReply{ClientSendUnixNanos: probe.GetClientSendUnixNanos(), ServerReceiveUnixNanos: s.timeline.LegacyNanos(t2), ProbeId: probe.GetProbeId(), ClientSendElapsedNanos: probe.GetClientSendElapsedNanos(), ServerReceiveElapsedNanos: t2}}}
				select {
				case responses <- reply:
				default:
					recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
					return
				}
			case *pb.ClientEvent_Pause:
				confirm = true
				accepted, actionErr = session.Control(stream.Context(), "pause", e.GetRequestId(), e.GetExpectedStateVersion(), 0, "", false)
			case *pb.ClientEvent_Seek:
				confirm = true
				ms := payload.Seek.GetPositionMillis()
				if ms < 0 || ms > int64((24*time.Hour)/time.Millisecond) {
					actionErr = room.ErrInvalidCommand
				} else {
					accepted, actionErr = session.Control(stream.Context(), "seek", e.GetRequestId(), e.GetExpectedStateVersion(), time.Duration(ms)*time.Millisecond, "", false)
				}
			case *pb.ClientEvent_HostTransfer:
				confirm = true
				accepted, actionErr = session.Control(stream.Context(), "transfer", e.GetRequestId(), e.GetExpectedStateVersion(), 0, payload.HostTransfer.GetNewHostId(), false)
			case *pb.ClientEvent_PermissionChange:
				confirm = true
				accepted, actionErr = session.Control(stream.Context(), "permissions", e.GetRequestId(), e.GetExpectedStateVersion(), 0, "", payload.PermissionChange.GetCollaborativePlayback())
			case *pb.ClientEvent_RemoveParticipant:
				confirm = true
				target := payload.RemoveParticipant.GetParticipantId()
				// Serialize admission revocation with invite joins. The actor
				// validates host authority before changing room membership.
				s.mu.Lock()
				accepted, actionErr = session.Control(stream.Context(), "remove", e.GetRequestId(), e.GetExpectedStateVersion(), 0, target, false)
				if actionErr == nil {
					delete(s.allowed[snap.ID], target)
				}
				s.mu.Unlock()
			case *pb.ClientEvent_EndRoom:
				confirm = true
				accepted, actionErr = session.Control(stream.Context(), "end", e.GetRequestId(), e.GetExpectedStateVersion(), 0, "", false)
			case *pb.ClientEvent_Heartbeat:
				select {
				case responses <- &pb.ServerEvent{Payload: &pb.ServerEvent_Heartbeat{Heartbeat: payload.Heartbeat}}:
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
			if actionErr == nil && confirm && hello.GetHello().GetCommandResults() {
				reply := &pb.ServerEvent{StateVersion: accepted.Version, Payload: &pb.ServerEvent_CommandAccepted{CommandAccepted: &pb.CommandAccepted{RequestId: e.GetRequestId(), ThroughSequence: accepted.Sequence, StateVersion: accepted.Version}}}
				select {
				case responses <- reply:
				default:
					recvDone <- status.Error(codes.ResourceExhausted, "response queue full")
					return
				}
			}
			if actionErr != nil {
				reply := &pb.ServerEvent{Payload: &pb.ServerEvent_Error{Error: &pb.RoomError{Code: commandCode(actionErr), Message: actionErr.Error(), RequestId: e.GetRequestId()}}}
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
	case <-expiry:
		return status.Error(codes.Unauthenticated, "access token expired")
	case <-s.ctx.Done():
		return status.Error(codes.Unavailable, "server stopping")
	case err := <-recvDone:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-session.Done():
		if errors.Is(session.Err(), room.ErrClosed) {
			timer := time.NewTimer(250 * time.Millisecond)
			defer timer.Stop()
			select {
			case err := <-writeDone:
				return err
			case <-stream.Context().Done():
				return stream.Context().Err()
			case <-timer.C:
				return nil
			}
		}
		return disconnectError(session.Err())
	}
}

func (s *Service) encodeEvent(e room.Event) *pb.ServerEvent {
	out := s.tag(&pb.ServerEvent{Sequence: e.Sequence, StateVersion: e.Version}, e.SessionID)
	switch e.Kind {
	case room.Joined:
		out.Payload = &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: e.Participant, Joined: true}}
	case room.Left:
		out.Payload = &pb.ServerEvent_Presence{Presence: &pb.Presence{ParticipantId: e.Participant, Joined: false}}
	case room.Prepare:
		out.Payload = &pb.ServerEvent_Prepare{Prepare: &pb.TrackPrepare{TrackId: e.TrackID, Generation: e.Playback.Generation, PositionMillis: e.Playback.Position.Milliseconds(), QueueItemId: e.Playback.QueueItemID, Provider: e.Playback.Provider, DurationMillis: e.Playback.Duration.Milliseconds(), AutoAdvance: e.Playback.AutoAdvance}}
	case room.Scheduled:
		out.Payload = &pb.ServerEvent_Schedule{Schedule: &pb.PlaybackSchedule{Generation: e.Playback.Generation, State: s.encodePlayback(e.Playback, e.SessionID)}}
	case room.HostChanged:
		out.Payload = &pb.ServerEvent_HostTransfer{HostTransfer: &pb.HostTransfer{NewHostId: e.Participant}}
	case room.QueueChanged:
		out.Payload = &pb.ServerEvent_Queue{Queue: encodeQueue(e.Queue)}
	case room.PermissionsChanged:
		out.Payload = &pb.ServerEvent_PermissionChange{PermissionChange: &pb.PermissionChange{CollaborativePlayback: e.CollaborativePlayback}}
	case room.RoomEnded:
		out.Payload = &pb.ServerEvent_RoomEnded{RoomEnded: &pb.EndRoom{}}
	case room.PlaybackUpdated:
		out.Payload = &pb.ServerEvent_PlaybackState{PlaybackState: s.encodePlayback(e.Playback, e.SessionID)}
	}
	return out
}

func commandCode(err error) string {
	switch {
	case errors.Is(err, room.ErrStale):
		return "STALE_STATE"
	case errors.Is(err, room.ErrDuplicate):
		return "DUPLICATE_REQUEST"
	case errors.Is(err, room.ErrForbidden):
		return "FORBIDDEN"
	case errors.Is(err, room.ErrReplaced):
		return "CONNECTION_REPLACED"
	case errors.Is(err, room.ErrBusy):
		return "OVERLOADED"
	case errors.Is(err, room.ErrClosed):
		return "ROOM_CLOSED"
	case errors.Is(err, room.ErrUnsupportedProvider):
		return "UNAVAILABLE_PROVIDER"
	case errors.Is(err, room.ErrUnknownDuration):
		return "UNKNOWN_DURATION"
	case errors.Is(err, room.ErrInvalidState):
		return "INVALID_STATE"
	default:
		return "INVALID_COMMAND"
	}
}

func disconnectError(err error) error {
	switch {
	case errors.Is(err, room.ErrClosed):
		return nil
	case errors.Is(err, room.ErrSlowConsumer):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, room.ErrRemoved):
		return status.Error(codes.PermissionDenied, err.Error())
	default:
		return status.Error(codes.Aborted, "connection replaced or participant disconnected")
	}
}
