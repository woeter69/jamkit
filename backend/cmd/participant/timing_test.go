package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

type timingService struct {
	pb.UnimplementedJamServiceServer
	snapshot       bool
	preparing      bool
	recoveryDelay  time.Duration
	staleReadiness atomic.Bool
	sentAt         chan time.Time
	done           chan struct{}
}

func (s *timingService) CreateRoom(context.Context, *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	return &pb.CreateRoomResponse{RoomId: "r", InviteCode: "invite"}, nil
}
func (s *timingService) Connect(stream grpc.BidiStreamingServer[pb.ClientEvent, pb.ServerEvent]) error {
	defer close(s.done)
	if _, err := stream.Recv(); err != nil {
		return err
	}
	// Legacy wall timestamps below are intentionally wrong; elapsed fields alone must drive playback.
	origin := time.Now().Add(-time.Second)
	mono := func() int64 { return int64(time.Since(origin)) }
	var sequence, version uint64 = 1, 1
	tagState := func(state *pb.PlaybackState) {
		if state != nil {
			state.ClockId = "test-clock"
			state.RoomSessionId = "test-session"
		}
	}
	send := func(event *pb.ServerEvent, shared bool) error {
		if shared {
			sequence++
			version++
			event.Sequence = sequence
			event.StateVersion = version
		}
		event.ClockId = "test-clock"
		event.RoomSessionId = "test-session"
		event.ServerElapsedNanos = mono()
		tagState(event.GetPlaybackState())
		if event.GetSchedule() != nil {
			tagState(event.GetSchedule().GetState())
		}
		return stream.Send(event)
	}
	state := &pb.RoomState{RoomId: "r", HostId: "alice", ParticipantIds: []string{"alice"}, LastSequence: sequence, StateVersion: version, ClockId: "test-clock", RoomSessionId: "test-session"}
	if s.snapshot {
		start := time.Now().Add(-100 * time.Millisecond)
		state.Playback = &pb.PlaybackState{TrackId: "tone", PositionMillis: 500, Status: pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING, Generation: 7, StateVersion: 1, ReferenceServerUnixNanos: start.Add(24 * time.Hour).UnixNano(), ScheduledStartUnixNanos: start.Add(24 * time.Hour).UnixNano(), ReferenceServerElapsedNanos: int64(start.Sub(origin)), ScheduledStartElapsedNanos: int64(start.Sub(origin))}
		if s.preparing {
			state.Playback.Status = pb.PlaybackStatus_PLAYBACK_STATUS_PREPARING
			state.Playback.ScheduledStartElapsedNanos = 0
		}
		tagState(state.Playback)
		s.sentAt <- time.Now()
	}
	if err := send(&pb.ServerEvent{Sequence: sequence, StateVersion: version, Payload: &pb.ServerEvent_Snapshot{Snapshot: state}}, false); err != nil {
		return err
	}
	if s.recoveryDelay > 0 {
		timer := time.NewTimer(s.recoveryDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
	if err := send(&pb.ServerEvent{Payload: &pb.ServerEvent_RecoveryComplete{RecoveryComplete: &pb.RecoveryComplete{ThroughSequence: sequence, StateVersion: version, PlaybackGeneration: state.GetPlayback().GetGeneration()}}}, false); err != nil {
		return err
	}
	probes := 0
	for {
		event, err := stream.Recv()
		if err != nil {
			return err
		}
		if probe := event.GetClockProbe(); probe != nil {
			now := mono()
			if err := send(&pb.ServerEvent{Payload: &pb.ServerEvent_ClockReply{ClockReply: &pb.ClockReply{ProbeId: probe.GetProbeId(), ClientSendElapsedNanos: probe.GetClientSendElapsedNanos(), ServerReceiveElapsedNanos: now, ServerSendElapsedNanos: now}}}, false); err != nil {
				return err
			}
			probes++
			if probes == 5 && s.preparing {
				if err := send(&pb.ServerEvent{Payload: &pb.ServerEvent_Schedule{Schedule: &pb.PlaybackSchedule{Generation: 7, State: &pb.PlaybackState{TrackId: "tone", Generation: 7, Status: pb.PlaybackStatus_PLAYBACK_STATUS_SCHEDULED, PositionMillis: 500, ScheduledStartElapsedNanos: mono() + int64(10*time.Millisecond)}}}}, true); err != nil {
					return err
				}
			}
			if probes == 5 && !s.snapshot {
				s.sentAt <- time.Now()
				events := []*pb.ServerEvent{
					{Payload: &pb.ServerEvent_Prepare{Prepare: &pb.TrackPrepare{TrackId: "obsolete", Generation: 1}}},
					{Payload: &pb.ServerEvent_PlaybackState{PlaybackState: &pb.PlaybackState{TrackId: "obsolete", Generation: 2, Status: pb.PlaybackStatus_PLAYBACK_STATUS_PAUSED}}},
					{Payload: &pb.ServerEvent_Prepare{Prepare: &pb.TrackPrepare{TrackId: "current", Generation: 3}}},
					// Another participant was ready: this schedule can precede our local
					// preparation. The client must wait, then catch up to the timeline.
					{Payload: &pb.ServerEvent_Schedule{Schedule: &pb.PlaybackSchedule{Generation: 3, State: &pb.PlaybackState{TrackId: "current", Generation: 3, Status: pb.PlaybackStatus_PLAYBACK_STATUS_SCHEDULED, ScheduledStartUnixNanos: time.Now().Add(24 * time.Hour).UnixNano(), ScheduledStartElapsedNanos: mono() + int64(10*time.Millisecond)}}}},
				}
				for _, e := range events {
					if err := send(e, true); err != nil {
						return err
					}
				}
			}
		}
		if readiness := event.GetReadiness(); readiness != nil && readiness.GetGeneration() == 1 {
			s.staleReadiness.Store(true)
		}
	}
}
func TestPreparationCancellationAndSnapshotCatchup(t *testing.T) {
	for _, scenario := range []string{"superseded-and-slow", "playing-snapshot", "preparing-snapshot-delayed-boundary"} {
		t.Run(scenario, func(t *testing.T) {
			snapshot := scenario != "superseded-and-slow"
			preparing := scenario == "preparing-snapshot-delayed-boundary"
			delay := 200 * time.Millisecond
			if preparing {
				delay = 0
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			root := t.TempDir()
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
			der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
			if err != nil {
				t.Fatal(err)
			}
			certFile, tokenFile := filepath.Join(root, "ca.pem"), filepath.Join(root, "token")
			if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(tokenFile, []byte("local-test"), 0600); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}})))
			service := &timingService{snapshot: snapshot, preparing: preparing, sentAt: make(chan time.Time, 1), done: make(chan struct{})}
			if preparing {
				service.recoveryDelay = 100 * time.Millisecond
			}
			pb.RegisterJamServiceServer(server, service)
			go func() { _ = server.Serve(listener) }()
			defer server.Stop()
			var out bytes.Buffer
			if err := run(ctx, options{addr: listener.Addr().String(), cert: certFile, tokenFile: tokenFile, user: "alice", create: "Test", preparationDelay: delay}, &out); err != nil {
				t.Fatalf("client: %v; %s", err, out.String())
			}
			select {
			case <-service.done:
			case <-ctx.Done():
				t.Fatal("server stream did not terminate")
			}
			sent := <-service.sentAt
			if !preparing && time.Since(sent) < 190*time.Millisecond {
				t.Fatal("client started before preparation completed")
			}
			if service.staleReadiness.Load() {
				t.Fatal("superseded preparation sent readiness")
			}
			decoder := json.NewDecoder(&out)
			var trigger map[string]any
			for {
				var event map[string]any
				err := decoder.Decode(&event)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if event["event"] == "trigger" {
					trigger = event
				}
			}
			if trigger == nil {
				t.Fatal("missing catchup trigger")
			}
			if snapshot && !preparing && trigger["position_millis"].(float64) < 700 {
				t.Fatalf("snapshot replayed from historical position: %v", trigger)
			}
		})
	}
}
