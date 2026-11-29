package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
)

type blockedRPC struct {
	done   chan struct{}
	once   sync.Once
	forced atomic.Bool
}

func (s *blockedRPC) GracefulStop() { <-s.done }
func (s *blockedRPC) Stop()         { s.forced.Store(true); s.once.Do(func() { close(s.done) }) }
func TestShutdownClosesBlockedHTTPAndRPCConnections(t *testing.T) {
	entered := make(chan struct{})
	exited := make(chan struct{})
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done(); close(exited) }))
	defer health.Close()
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		response, err := http.Get(health.URL)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("HTTP handler did not start")
	}
	rpc := &blockedRPC{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- shutdownServers(ctx, rpc, health.Config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown exceeded its bound")
	}
	if !rpc.forced.Load() {
		t.Fatal("blocked RPC was not force stopped")
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("HTTP connection remained open")
	}
	select {
	case <-clientDone:
	case <-time.After(time.Second):
		t.Fatal("HTTP client remained blocked")
	}
}
func TestGracefulShutdownWithoutActiveRequests(t *testing.T) {
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer health.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := shutdownServers(ctx, grpc.NewServer(), health.Config, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
}
