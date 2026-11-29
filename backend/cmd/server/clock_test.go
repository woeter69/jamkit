package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestClockFenceLatchesDiscontinuity(t *testing.T) {
	for _, tc := range []struct {
		name          string
		wall, elapsed time.Duration
	}{
		{"stopped elapsed", time.Second, 0},
		{"wall backwards", -time.Second, time.Millisecond},
		{"elapsed backwards", time.Millisecond, -time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wall := time.Unix(100, 0)
			elapsed := int64(time.Second)
			f := newClockFence(func() (time.Time, int64) { return wall, elapsed })
			wall = wall.Add(tc.wall)
			elapsed += int64(tc.elapsed)
			if status.Code(f.check()) != codes.Unavailable {
				t.Fatal("clock change accepted")
			}
			select {
			case <-f.done:
			default:
				t.Fatal("shutdown not signaled")
			}
			wall = time.Unix(100, 0)
			elapsed = int64(time.Second)
			if status.Code(f.check()) != codes.Unavailable {
				t.Fatal("failure was not latched")
			}
		})
	}
}

func TestClockFenceNormalProgressAndUnaryBoundaries(t *testing.T) {
	wall := time.Unix(100, 0)
	var elapsed int64
	f := newClockFence(func() (time.Time, int64) { return wall, elapsed })
	wall = wall.Add(10 * time.Second)
	elapsed += int64(10 * time.Second)
	if err := f.check(); err != nil {
		t.Fatal(err)
	}
	called := 0
	response, err := f.unary(context.Background(), nil, nil, func(context.Context, any) (any, error) {
		called++
		wall = wall.Add(time.Second)
		return "applied", nil
	})
	if response != nil || status.Code(err) != codes.Unavailable || called != 1 {
		t.Fatalf("post-handler fence: %v %v %d", response, err, called)
	}
	_, err = f.unary(context.Background(), nil, nil, func(context.Context, any) (any, error) { called++; return nil, nil })
	if status.Code(err) != codes.Unavailable || called != 1 {
		t.Fatal("handler admitted after failure")
	}
}

type clockTestStream struct {
	grpc.ServerStream
	recv  func() error
	sends int
}

func (s *clockTestStream) RecvMsg(any) error { return s.recv() }
func (s *clockTestStream) SendMsg(any) error { s.sends++; return nil }

func TestClockFenceStreamBoundaries(t *testing.T) {
	wall := time.Unix(100, 0)
	f := newClockFence(func() (time.Time, int64) { return wall, 0 })
	raw := &clockTestStream{recv: func() error { wall = wall.Add(time.Second); return nil }}
	err := f.stream(nil, raw, nil, func(_ any, stream grpc.ServerStream) error {
		if err := stream.SendMsg(nil); err != nil {
			t.Fatal(err)
		}
		if status.Code(stream.RecvMsg(nil)) != codes.Unavailable {
			t.Fatal("received stale-clock command")
		}
		return stream.SendMsg(nil)
	})
	if status.Code(err) != codes.Unavailable || raw.sends != 1 {
		t.Fatal("sent after discontinuity")
	}
	called := false
	err = f.stream(nil, raw, nil, func(any, grpc.ServerStream) error { called = true; return nil })
	if called || status.Code(err) != codes.Unavailable {
		t.Fatal("stream admitted after failure")
	}
}

func TestClockDiscontinuityStopsTLSRoomsAndRestartUsesFreshIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "clock-test", "client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "clock-test", "client")
	if err != nil {
		t.Fatal(err)
	}
	cert, trust, err := testTLS()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issuer.Issue("clock-host", time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	clientCtx := metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+raw))
	var oldRoom, oldClock, oldSession string
	for generation := 0; generation < 2; generation++ {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		health, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = health.Close() })
		var jump atomic.Int64
		origin := time.Now()
		fence := newClockFence(func() (time.Time, int64) {
			now := time.Now()
			return now.Add(time.Duration(jump.Load())), int64(now.Sub(origin))
		})
		done := make(chan error, 1)
		go func() {
			done <- serveWithClock(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), listener, health, cert, verifier, fence)
		}()
		conn, err := grpc.NewClient("passthrough:///"+listener.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(trust)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		client := pb.NewJamServiceClient(conn)
		if generation > 0 {
			_, err := client.GetRoomState(clientCtx, &pb.GetRoomStateRequest{RoomId: oldRoom})
			if status.Code(err) != codes.NotFound {
				t.Fatalf("old room survived restart: %v", err)
			}
		}
		created, err := client.CreateRoom(clientCtx, &pb.CreateRoomRequest{Name: "clock fence"})
		if err != nil {
			t.Fatal(err)
		}
		stream, err := client.Connect(clientCtx)
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: "clock-host"}}}); err != nil {
			t.Fatal(err)
		}
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetClockId() == "" || event.GetRoomSessionId() == "" {
			t.Fatal("missing clock/session identity")
		}
		if generation > 0 && (oldClock == event.ClockId || oldSession == event.RoomSessionId || oldRoom == created.RoomId) {
			t.Fatal("restart reused identity")
		}
		oldClock, oldSession, oldRoom = event.ClockId, event.RoomSessionId, created.RoomId
		// No incoming traffic is needed: the periodic monitor must notice this.
		jump.Store(int64(time.Second))
		select {
		case err := <-done:
			if !errors.Is(err, errClockDiscontinuity) {
				t.Fatalf("shutdown cause: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("clock failure did not stop server")
		}
		for {
			if _, err := stream.Recv(); err != nil {
				break
			}
		}
		_ = conn.Close()
	}
}
