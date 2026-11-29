package transport

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

func smallRequestPolicy() requestPolicy {
	return requestPolicy{rate: 1, burst: 2, concurrent: 1, keys: 2, idle: time.Minute}
}

func TestRequestLimiterRefillConcurrencyAndRelease(t *testing.T) {
	now := time.Unix(100, 0)
	l := newRequestLimiter(smallRequestPolicy(), func() time.Time { return now })
	release, err := l.acquire("a")
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.acquire("a")
	requireCode(t, err, codes.ResourceExhausted)
	release()
	release() // A repeated cleanup must not free somebody else's slot.
	release, err = l.acquire("a")
	if err != nil {
		t.Fatal(err)
	}
	if l.buckets["a"].active != 1 {
		t.Fatal("incorrect active count")
	}
	release()
	_, err = l.acquire("a")
	requireCode(t, err, codes.ResourceExhausted)
	now = now.Add(-time.Second)
	_, err = l.acquire("a")
	requireCode(t, err, codes.ResourceExhausted)
	now = now.Add(1500 * time.Millisecond)
	_, err = l.acquire("a")
	requireCode(t, err, codes.ResourceExhausted)
	now = now.Add(500 * time.Millisecond)
	release, err = l.acquire("a")
	if err != nil {
		t.Fatal("one second did not replenish one request", err)
	}
	release()
	now = now.Add(time.Hour)
	for i := 0; i < 2; i++ {
		release, err = l.acquire("a")
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	_, err = l.acquire("a")
	requireCode(t, err, codes.ResourceExhausted)
}

func TestRequestLimiterBoundsRegistryAndPreservesReservations(t *testing.T) {
	now := time.Unix(100, 0)
	l := newRequestLimiter(smallRequestPolicy(), func() time.Time { return now })
	releaseA, err := l.acquire("a")
	if err != nil {
		t.Fatal(err)
	}
	releaseB, err := l.acquire("b")
	if err != nil {
		t.Fatal(err)
	}
	releaseB()
	_, err = l.acquire("c")
	requireCode(t, err, codes.ResourceExhausted)
	if len(l.buckets) != 2 {
		t.Fatal("unbounded registry")
	}
	now = now.Add(time.Minute)
	releaseC, err := l.acquire("c")
	if err != nil {
		t.Fatal(err)
	}
	if l.buckets["a"] == nil || l.buckets["b"] != nil || len(l.buckets) != 2 {
		t.Fatal("evicted live reservation or kept expired idle key")
	}
	releaseA()
	_, err = l.acquire("d")
	requireCode(t, err, codes.ResourceExhausted)
	releaseC()
	now = now.Add(time.Minute)
	releaseD, err := l.acquire("d")
	if err != nil {
		t.Fatal(err)
	}
	releaseD()
}

func TestRequestLimiterConcurrentAdmissions(t *testing.T) {
	l := newRequestLimiter(requestPolicy{rate: 1, burst: 100, concurrent: 4, keys: 1, idle: time.Minute}, time.Now)
	var attempts, workers sync.WaitGroup
	var accepted atomic.Int64
	finish := make(chan struct{})
	for i := 0; i < 100; i++ {
		attempts.Add(1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			release, err := l.acquire("same")
			if err == nil {
				accepted.Add(1)
			}
			attempts.Done()
			if err == nil {
				<-finish
				release()
			}
		}()
	}
	attempts.Wait()
	if accepted.Load() != 4 {
		t.Errorf("admitted %d, want 4", accepted.Load())
	}
	close(finish)
	workers.Wait()
	if l.buckets["same"].active != 0 {
		t.Fatal("leaked reservations")
	}
}

func TestSocketIPUsesCanonicalPeerAndIgnoresForwardingHeaders(t *testing.T) {
	for _, ip := range []net.IP{net.IP{192, 0, 2, 1}, net.ParseIP("::ffff:192.0.2.1")} {
		ctx := peer.NewContext(context.Background(), &peer.Peer{Addr: &net.TCPAddr{IP: ip, Port: 12345}})
		ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("x-forwarded-for", "198.51.100.2", "forwarded", "for=198.51.100.3"))
		key, err := socketIP(ctx)
		if err != nil || key != "192.0.2.1" {
			t.Fatalf("IP: %q %v", key, err)
		}
	}
	for _, ctx := range []context.Context{context.Background(), peer.NewContext(context.Background(), &peer.Peer{}), peer.NewContext(context.Background(), &peer.Peer{Addr: &net.UnixAddr{Name: "socket", Net: "unix"}})} {
		_, err := socketIP(ctx)
		requireCode(t, err, codes.Unavailable)
	}
}

func TestRPCAdmissionChargesInvalidAuthAndUsesVerifiedSubject(t *testing.T) {
	issuer, verifier := libraryKeys(t)
	s, err := NewAuthenticatedServer(context.Background(), time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewRPCAdmission(s)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a.ips = newRequestLimiter(requestPolicy{rate: 1, burst: 4, concurrent: 2, keys: 2, idle: time.Minute}, func() time.Time { return now })
	a.accounts = newRequestLimiter(smallRequestPolicy(), func() time.Time { return now })
	ctx := peer.NewContext(context.Background(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 12345}})
	_, err = a.acquire(ctx)
	requireCode(t, err, codes.Unauthenticated)
	if len(a.accounts.buckets) != 0 || a.ips.buckets["192.0.2.1"].active != 0 {
		t.Fatal("invalid auth allocated an account or leaked IP slot")
	}
	for i := 0; i < 2; i++ {
		token, err := issuer.Issue("alice", now, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		user := metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+token, "x-demo-user", string(rune('a'+i))))
		release, err := a.acquire(user)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	token, err := issuer.Issue("alice", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	user := metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+token, "x-demo-user", "bob"))
	_, err = a.acquire(user)
	requireCode(t, err, codes.ResourceExhausted)
	otherIP := peer.NewContext(user, &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("192.0.2.2"), Port: 9999}})
	_, err = a.acquire(otherIP)
	requireCode(t, err, codes.ResourceExhausted)
	if len(a.accounts.buckets) != 1 {
		t.Fatal("token rotation or forged headers changed account key")
	}
	_, err = a.acquire(ctx)
	requireCode(t, err, codes.ResourceExhausted)
	if a.ips.buckets["192.0.2.1"].active != 0 {
		t.Fatal("account rejection leaked IP slot")
	}
}

type admissionStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s admissionStream) Context() context.Context { return s.ctx }

func TestRPCAdmissionHandlersReleaseOnErrorAndPanic(t *testing.T) {
	issuer, verifier := libraryKeys(t)
	s, err := NewAuthenticatedServer(context.Background(), time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewRPCAdmission(s)
	if err != nil {
		t.Fatal(err)
	}
	token, err := issuer.Issue("alice", time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx := peer.NewContext(metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token)), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}})
	_, err = a.Unary(ctx, nil, nil, func(context.Context, any) (any, error) { return nil, context.Canceled })
	if err != context.Canceled {
		t.Fatal(err)
	}
	err = a.Stream(nil, admissionStream{ctx: ctx}, nil, func(any, grpc.ServerStream) error { return context.Canceled })
	if err != context.Canceled {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("test handler did not panic")
			}
		}()
		_, _ = a.Unary(ctx, nil, nil, func(context.Context, any) (any, error) { panic("handler") })
	}()
	if a.accounts.buckets["alice"].active != 0 || a.ips.buckets["192.0.2.1"].active != 0 {
		t.Fatal("handler cleanup leaked reservation")
	}
	if _, err := NewRPCAdmission(nil); err == nil {
		t.Fatal("nil service accepted")
	}
	if _, err := NewRPCAdmission(NewDemoServer(context.Background(), time.Now, "demo")); err == nil {
		t.Fatal("demo identities accepted")
	}
}
