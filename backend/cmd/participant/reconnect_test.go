package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/clientstate"
	"appljamkit/backend/internal/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

type connectionRecord struct {
	hello  *pb.ConnectHello
	probes int
}
type faultService struct {
	pb.JamServiceServer
	mu                     sync.Mutex
	mode                   string
	terminal               codes.Code
	dropped                bool
	creates, queues, plays int
	connections            []*connectionRecord
}

func (s *faultService) CreateRoom(ctx context.Context, req *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	s.mu.Lock()
	s.creates++
	s.mu.Unlock()
	return s.JamServiceServer.CreateRoom(ctx, req)
}
func (s *faultService) Connect(stream grpc.BidiStreamingServer[pb.ClientEvent, pb.ServerEvent]) error {
	record := &connectionRecord{}
	s.mu.Lock()
	s.connections = append(s.connections, record)
	s.mu.Unlock()
	if s.terminal != codes.OK {
		return status.Error(s.terminal, "injected terminal status")
	}
	return s.JamServiceServer.Connect(&faultStream{BidiStreamingServer: stream, service: s, record: record})
}

type faultStream struct {
	grpc.BidiStreamingServer[pb.ClientEvent, pb.ServerEvent]
	service *faultService
	record  *connectionRecord
}

func (s *faultStream) Recv() (*pb.ClientEvent, error) {
	e, err := s.BidiStreamingServer.Recv()
	if err != nil {
		return e, err
	}
	s.service.mu.Lock()
	defer s.service.mu.Unlock()
	if e.GetHello() != nil {
		s.record.hello = e.GetHello()
	}
	if e.GetClockProbe() != nil {
		s.record.probes++
	}
	if e.GetPlay() != nil {
		s.service.plays++
	}
	if e.GetQueue() != nil {
		s.service.queues++
		if s.service.mode == "before-queue" && !s.service.dropped {
			s.service.dropped = true
			return nil, status.Error(codes.Unavailable, "lost before command applied")
		}
	}
	return e, nil
}
func (s *faultStream) Send(e *pb.ServerEvent) error {
	s.service.mu.Lock()
	drop := !s.service.dropped && ((s.service.mode == "queue" && e.GetQueue() != nil) || (s.service.mode == "schedule" && e.GetSchedule() != nil))
	if drop {
		s.service.dropped = true
	}
	s.service.mu.Unlock()
	if drop {
		return status.Error(codes.Unavailable, "lost committed event")
	}
	return s.BidiStreamingServer.Send(e)
}
func reconnectFixture(t *testing.T, service *faultService) (context.Context, options) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "test", "participant")
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "test", "participant")
	if err != nil {
		t.Fatal(err)
	}
	token, err := issuer.Issue("alice", time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	service.JamServiceServer, err = transport.NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile := filepath.Join(dir, "ca.pem")
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}})))
	pb.RegisterJamServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return ctx, options{addr: listener.Addr().String(), cert: certFile, tokenFile: tokenFile, user: "alice", create: "Reconnect", track: "tone", waitParticipants: 1, reconnects: 3}
}

func TestReconnectReconcilesCommittedCommands(t *testing.T) {
	for _, mode := range []string{"queue", "schedule"} {
		t.Run(mode, func(t *testing.T) {
			service := &faultService{mode: mode}
			ctx, o := reconnectFixture(t, service)
			var out bytes.Buffer
			if err := run(ctx, o, &out); err != nil {
				t.Fatalf("participant: %v\n%s", err, out.String())
			}
			service.mu.Lock()
			defer service.mu.Unlock()
			if !service.dropped || service.creates != 1 || service.queues != 1 || service.plays != 1 || len(service.connections) != 2 {
				t.Fatalf("unexpected retries: creates=%d queues=%d plays=%d connections=%d\n%s", service.creates, service.queues, service.plays, len(service.connections), out.String())
			}
			next := service.connections[1]
			if next.hello.GetKnownClockId() == "" || next.hello.GetKnownRoomSessionId() == "" || next.hello.GetLastSeenSequence() == 0 || next.probes < 5 {
				t.Fatalf("reconnect did not recover and resample: %+v", next)
			}
			if bytes.Count(out.Bytes(), []byte(`"event":"trigger"`)) != 1 {
				t.Fatalf("unexpected playback triggers: %s", out.String())
			}
		})
	}
}
func TestReconnectDoesNotReplayUncertainCommand(t *testing.T) {
	service := &faultService{mode: "before-queue"}
	ctx, o := reconnectFixture(t, service)
	var out bytes.Buffer
	if err := run(ctx, o, &out); !errors.Is(err, clientstate.ErrCommandUncertain) {
		t.Fatalf("uncertain command: %v\n%s", err, out.String())
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.creates != 1 || service.queues != 1 || service.plays != 0 || len(service.connections) != 2 {
		t.Fatalf("uncertain mutation replayed: creates=%d queues=%d plays=%d connections=%d", service.creates, service.queues, service.plays, len(service.connections))
	}
}
func TestReconnectPreservesTerminalStatus(t *testing.T) {
	for _, code := range []codes.Code{codes.Aborted, codes.PermissionDenied, codes.Unauthenticated, codes.NotFound} {
		t.Run(code.String(), func(t *testing.T) {
			service := &faultService{terminal: code}
			ctx, o := reconnectFixture(t, service)
			var out bytes.Buffer
			if err := run(ctx, o, &out); status.Code(err) != code {
				t.Fatalf("terminal status: %v\n%s", err, out.String())
			}
			service.mu.Lock()
			defer service.mu.Unlock()
			if len(service.connections) != 1 {
				t.Fatalf("terminal failure retried %d times", len(service.connections))
			}
		})
	}
}
func TestReconnectBudgetIsBounded(t *testing.T) {
	service := &faultService{terminal: codes.Unavailable}
	ctx, o := reconnectFixture(t, service)
	o.reconnects = 2
	var out bytes.Buffer
	if err := run(ctx, o, &out); status.Code(err) != codes.Unavailable {
		t.Fatalf("retry exhaustion: %v", err)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.connections) != 3 || service.creates != 1 {
		t.Fatalf("unbounded attempts: connections=%d creates=%d", len(service.connections), service.creates)
	}
}

type observingWriter struct {
	bytes.Buffer
	observe func([]byte)
}

func (w *observingWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if err == nil && w.observe != nil {
		w.observe(p)
	}
	return n, err
}
func TestParticipantFollowsDemoCompletion(t *testing.T) {
	service := &faultService{}
	parent, o := reconnectFixture(t, service)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	o.trackDuration = 80 * time.Millisecond
	o.stayConnected = true
	out := &observingWriter{observe: func(p []byte) {
		if bytes.Contains(p, []byte(`"event":"ended"`)) {
			cancel()
		}
	}}
	if err := run(ctx, o, out); !errors.Is(err, context.Canceled) {
		t.Fatalf("participant completion: %v\n%s", err, out.String())
	}
	if bytes.Count(out.Bytes(), []byte(`"event":"trigger"`)) != 1 || bytes.Count(out.Bytes(), []byte(`"event":"ended"`)) != 1 || !bytes.Contains(out.Bytes(), []byte(`"position_millis":80`)) {
		t.Fatalf("missing completion after trigger: %s", out.String())
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.creates != 1 || service.queues != 1 || service.plays != 1 || len(service.connections) != 1 {
		t.Fatalf("completion changed bootstrap: %+v", service)
	}
}
