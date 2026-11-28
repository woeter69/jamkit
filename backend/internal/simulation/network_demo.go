package simulation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clock"
	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

type NetworkParticipant struct {
	ID                    string
	SimulatedClockOffset  time.Duration
	EstimatedServerOffset time.Duration
	RTT                   time.Duration
	ClockUncertainty      time.Duration
	ScheduledLocal        time.Time
	ActualLocalTrigger    time.Time
	TriggerError          time.Duration
}

type NetworkResult struct {
	RoomID, TrackID         string
	ScheduledServerTime     time.Time
	QueueItems              int
	RecoveredAfterReconnect bool
	InjectedDriftAssessment time.Duration
	SuggestedSeek           bool
	Participants            []NetworkParticipant
	MaximumTriggerSkew      time.Duration
}

// RunNetworkDemo uses real loopback TLS/gRPC streams and Go timers. It does not
// play audio. Each participant simulates a different wall-clock offset.
func RunNetworkDemo(ctx context.Context) (NetworkResult, error) {
	serverTLS, clientTLS, err := ephemeralTLS()
	if err != nil {
		return NetworkResult{}, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return NetworkResult{}, err
	}
	defer listener.Close()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return NetworkResult{}, err
	}
	token := hex.EncodeToString(secret[:])
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(serverTLS)), grpc.MaxRecvMsgSize(64*1024), grpc.MaxSendMsgSize(64*1024))
	pb.RegisterJamServiceServer(server, transport.NewDemoServer(ctx, time.Now, token))
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///"+listener.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(clientTLS)))
	if err != nil {
		return NetworkResult{}, err
	}
	defer conn.Close()
	client := pb.NewJamServiceClient(conn)
	peerContext := func(id string) context.Context {
		return metadata.NewOutgoingContext(ctx, metadata.Pairs("x-demo-user", id, "authorization", "Bearer "+token))
	}
	created, err := client.CreateRoom(peerContext("alice"), &pb.CreateRoomRequest{Name: "TLS demo"})
	if err != nil {
		return NetworkResult{}, err
	}
	type peer struct {
		id       string
		offset   time.Duration
		stream   grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent]
		estimate clock.Estimate
	}
	peers := []peer{{id: "alice", offset: -32 * time.Millisecond}, {id: "bob", offset: 47 * time.Millisecond}, {id: "carol", offset: -91 * time.Millisecond}}
	for i := range peers {
		p := &peers[i]
		if p.id != "alice" {
			joined, err := client.JoinRoom(peerContext(p.id), &pb.JoinRoomRequest{InviteCode: created.InviteCode})
			if err != nil {
				return NetworkResult{}, err
			}
			if joined.GetRoomId() != created.GetRoomId() {
				return NetworkResult{}, errors.New("joined wrong room")
			}
		}
		p.stream, err = client.Connect(peerContext(p.id))
		if err != nil {
			return NetworkResult{}, err
		}
		if err := p.stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: p.id}}}); err != nil {
			return NetworkResult{}, err
		}
	}
	var state *pb.RoomState
	for {
		state, err = client.GetRoomState(peerContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
		if err == nil && len(state.GetParticipantIds()) == len(peers) {
			break
		}
		select {
		case <-ctx.Done():
			return NetworkResult{}, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	for i := range peers {
		p := &peers[i]
		samples := make([]clock.Sample, 0, 5)
		for j := 0; j < 5; j++ {
			t1 := time.Now().Add(p.offset).UnixNano()
			if err := p.stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ClientSendUnixNanos: t1}}}); err != nil {
				return NetworkResult{}, err
			}
			reply, err := receiveUntil(p.stream, func(e *pb.ServerEvent) bool { return e.GetClockReply() != nil })
			if err != nil {
				return NetworkResult{}, err
			}
			t4 := time.Now().Add(p.offset).UnixNano()
			r := reply.GetClockReply()
			samples = append(samples, clock.Sample{T1: time.Unix(0, t1), T2: time.Unix(0, r.ServerReceiveUnixNanos), T3: time.Unix(0, r.ServerSendUnixNanos), T4: time.Unix(0, t4)})
		}
		p.estimate, err = clock.EstimateSamples(samples)
		if err != nil {
			return NetworkResult{}, err
		}
	}
	if err := peers[1].stream.Send(&pb.ClientEvent{RequestId: "network-demo-queue", ExpectedStateVersion: state.StateVersion, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "demo-item-1", Provider: "demo", TrackId: "tone-A"}}}}); err != nil {
		return NetworkResult{}, err
	}
	for i := range peers {
		e, err := receiveUntil(peers[i].stream, func(e *pb.ServerEvent) bool { return e.GetQueue() != nil })
		if err != nil {
			return NetworkResult{}, err
		}
		if len(e.GetQueue().GetItems()) != 1 {
			return NetworkResult{}, errors.New("queue fan-out mismatch")
		}
	}
	state, err = client.GetRoomState(peerContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
	if err != nil {
		return NetworkResult{}, err
	}
	if err := peers[0].stream.Send(&pb.ClientEvent{RequestId: "network-demo-play", ExpectedStateVersion: state.StateVersion, Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: "demo:tone-A"}}}); err != nil {
		return NetworkResult{}, err
	}
	var generation uint64
	for i := range peers {
		prepare, err := receiveUntil(peers[i].stream, func(e *pb.ServerEvent) bool { return e.GetPrepare() != nil })
		if err != nil {
			return NetworkResult{}, err
		}
		if generation == 0 {
			generation = prepare.GetPrepare().GetGeneration()
		}
		if prepare.GetPrepare().GetGeneration() != generation {
			return NetworkResult{}, errors.New("inconsistent prepare generation")
		}
	}
	for i := range peers {
		if err := peers[i].stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: generation, Ready: true}}}); err != nil {
			return NetworkResult{}, err
		}
	}
	result := NetworkResult{RoomID: created.RoomId, TrackID: "demo:tone-A", QueueItems: len(state.GetQueue().GetItems())}
	for i := range peers {
		scheduled, err := receiveUntil(peers[i].stream, func(e *pb.ServerEvent) bool { return e.GetSchedule() != nil })
		if err != nil {
			return NetworkResult{}, err
		}
		start := time.Unix(0, scheduled.GetSchedule().GetState().GetScheduledStartUnixNanos())
		if i == 0 {
			result.ScheduledServerTime = start
		} else if !result.ScheduledServerTime.Equal(start) {
			return NetworkResult{}, errors.New("inconsistent scheduled start")
		}
		p := peers[i]
		localNow := time.Now().Add(p.offset)
		result.Participants = append(result.Participants, NetworkParticipant{ID: p.id, SimulatedClockOffset: p.offset, EstimatedServerOffset: p.estimate.Offset, RTT: p.estimate.RTT, ClockUncertainty: p.estimate.Uncertainty, ScheduledLocal: playback.Deadline(localNow, start, p.estimate.Offset)})
	}
	// All timers wait concurrently. A local simulated wall clock is translated
	// back to this process's monotonic clock only for the timer test.
	type trigger struct {
		index  int
		actual time.Time
	}
	triggered := make(chan trigger, len(peers))
	for i := range result.Participants {
		go func(index int) {
			p := result.Participants[index]
			wait := time.Until(p.ScheduledLocal.Add(-p.SimulatedClockOffset))
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			triggered <- trigger{index: index, actual: time.Now().Add(p.SimulatedClockOffset)}
		}(i)
	}
	var min, max time.Time
	for range peers {
		select {
		case t := <-triggered:
			p := &result.Participants[t.index]
			p.ActualLocalTrigger = t.actual
			p.TriggerError = t.actual.Sub(p.ScheduledLocal)
			serverEquivalent := t.actual.Add(-p.SimulatedClockOffset)
			if min.IsZero() || serverEquivalent.Before(min) {
				min = serverEquivalent
			}
			if max.IsZero() || serverEquivalent.After(max) {
				max = serverEquivalent
			}
		case <-ctx.Done():
			return NetworkResult{}, ctx.Err()
		case err := <-serveDone:
			return NetworkResult{}, fmt.Errorf("gRPC server exited: %w", err)
		}
	}
	result.MaximumTriggerSkew = max.Sub(min)
	playingEvent, err := receiveUntil(peers[0].stream, func(e *pb.ServerEvent) bool {
		return e.GetPlaybackState() != nil && e.GetPlaybackState().GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING
	})
	if err != nil {
		return NetworkResult{}, err
	}
	expectedMillis := time.Since(result.ScheduledServerTime).Milliseconds()
	if expectedMillis < 0 {
		expectedMillis = 0
	}
	if err := peers[0].stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Drift{Drift: &pb.DriftReport{PlaybackStateVersion: playingEvent.GetPlaybackState().GetStateVersion(), ReportedPositionMillis: expectedMillis + 2000, CanSeek: true, ClockUncertaintyNanos: int64(peers[0].estimate.Uncertainty)}}}); err != nil {
		return NetworkResult{}, err
	}
	driftEvent, err := receiveUntil(peers[0].stream, func(e *pb.ServerEvent) bool { return e.GetDriftAssessment() != nil })
	if err != nil {
		return NetworkResult{}, err
	}
	result.InjectedDriftAssessment = time.Duration(driftEvent.GetDriftAssessment().GetDriftMillis()) * time.Millisecond
	result.SuggestedSeek = driftEvent.GetDriftAssessment().GetAction() == pb.DriftAction_DRIFT_ACTION_SUGGEST_SEEK
	if err := peers[2].stream.CloseSend(); err != nil {
		return NetworkResult{}, err
	}
	for {
		state, err = client.GetRoomState(peerContext("alice"), &pb.GetRoomStateRequest{RoomId: created.RoomId})
		if err == nil && len(state.GetParticipantIds()) == 2 {
			break
		}
		select {
		case <-ctx.Done():
			return NetworkResult{}, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	reconnected, err := client.Connect(peerContext("carol"))
	if err != nil {
		return NetworkResult{}, err
	}
	if err := reconnected.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: "carol", LastSeenSequence: state.LastSequence}}}); err != nil {
		return NetworkResult{}, err
	}
	first, err := reconnected.Recv()
	if err != nil {
		return NetworkResult{}, err
	}
	snapshot := first.GetSnapshot()
	if snapshot == nil || len(snapshot.GetParticipantIds()) != 3 || len(snapshot.GetQueue().GetItems()) != 1 || snapshot.GetPlayback().GetScheduledStartUnixNanos() != result.ScheduledServerTime.UnixNano() {
		return NetworkResult{}, errors.New("reconnect state mismatch")
	}
	result.RecoveredAfterReconnect = true
	return result, nil
}

func receiveUntil(stream grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent], match func(*pb.ServerEvent) bool) (*pb.ServerEvent, error) {
	for {
		e, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		if e.GetError() != nil {
			return nil, fmt.Errorf("room command rejected: %s", e.GetError().Message)
		}
		if match(e) {
			return e, nil
		}
	}
}

func ephemeralTLS() (*tls.Config, *tls.Config, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}}, &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "localhost"}, nil
}
