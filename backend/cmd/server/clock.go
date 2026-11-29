package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"appljamkit/backend/internal/clock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errClockDiscontinuity = errors.New("server clock discontinuity; restart required")

// clockFence latches a discontinuity for the lifetime of this server. Each
// production sample derives wall and elapsed time from the same time.Now call.
// Sampling cannot establish physical suspend behavior or recall an in-flight send.
type clockFence struct {
	mu     sync.Mutex
	guard  clock.Guard
	sample func() (time.Time, int64)
	done   chan struct{}
	failed bool
}

func newClockFence(sample func() (time.Time, int64)) *clockFence {
	if sample == nil {
		origin := time.Now()
		sample = func() (time.Time, int64) {
			now := time.Now()
			return now, int64(now.Sub(origin))
		}
	}
	f := &clockFence{sample: sample, done: make(chan struct{})}
	f.check()
	return f
}

func (f *clockFence) check() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.failed {
		wall, elapsed := f.sample()
		if f.guard.Observe(wall, elapsed) {
			f.failed = true
			close(f.done)
		}
	}
	if f.failed {
		return status.Error(codes.Unavailable, errClockDiscontinuity.Error())
	}
	return nil
}

func (f *clockFence) watch(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.done:
			return
		case <-ticker.C:
			if f.check() != nil {
				return
			}
		}
	}
}

func (f *clockFence) unary(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	response, err := handler(ctx, req)
	if clockErr := f.check(); clockErr != nil {
		return nil, clockErr
	}
	return response, err
}

func (f *clockFence) stream(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if err := f.check(); err != nil {
		return err
	}
	return handler(srv, &clockStream{ServerStream: stream, fence: f})
}

type clockStream struct {
	grpc.ServerStream
	fence *clockFence
}

func (s *clockStream) SendMsg(m any) error {
	if err := s.fence.check(); err != nil {
		return err
	}
	return s.ServerStream.SendMsg(m)
}

func (s *clockStream) RecvMsg(m any) error {
	if err := s.fence.check(); err != nil {
		return err
	}
	err := s.ServerStream.RecvMsg(m)
	if clockErr := s.fence.check(); clockErr != nil {
		return clockErr
	}
	return err
}
