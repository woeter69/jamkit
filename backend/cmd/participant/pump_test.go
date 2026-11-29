package main

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
	"google.golang.org/grpc"
)

type blockedClientStream struct {
	grpc.ClientStream
	ctx                     context.Context
	sending, sent, received chan struct{}
}

func (s *blockedClientStream) Send(*pb.ClientEvent) error {
	close(s.sending)
	<-s.ctx.Done()
	close(s.sent)
	return s.ctx.Err()
}
func (s *blockedClientStream) Recv() (*pb.ServerEvent, error) {
	<-s.ctx.Done()
	close(s.received)
	return nil, s.ctx.Err()
}
func TestPumpBoundsBlockedSendAndStopsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &blockedClientStream{ctx: ctx, sending: make(chan struct{}), sent: make(chan struct{}), received: make(chan struct{})}
	pump := newPump(ctx, cancel, stream, func() int64 { return 0 })
	if err := pump.send(&pb.ClientEvent{}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-pump.errors:
		if !errors.Is(err, clientstate.ErrSendTimeout) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("blocked send was not bounded")
	}
	for _, done := range []<-chan struct{}{stream.sent, stream.received, pump.readDone} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("stream worker did not stop")
		}
	}
}
func TestPumpBoundsOutgoingQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &blockedClientStream{ctx: ctx, sending: make(chan struct{}), sent: make(chan struct{}), received: make(chan struct{})}
	pump := newPump(ctx, cancel, stream, func() int64 { return 0 })
	if err := pump.send(&pb.ClientEvent{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stream.sending:
	case <-time.After(time.Second):
		t.Fatal("writer did not start")
	}
	for i := 0; i < 16; i++ {
		if err := pump.send(&pb.ClientEvent{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := pump.send(&pb.ClientEvent{}); !errors.Is(err, clientstate.ErrOutbound) {
		t.Fatalf("unbounded outgoing queue: %v", err)
	}
	cancel()
	select {
	case <-stream.sent:
	case <-time.After(time.Second):
		t.Fatal("cancel did not stop writer")
	}
}
