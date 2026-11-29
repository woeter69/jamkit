package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// RPCAdmission shares admission budgets across JamService and LibraryService.
// It is installed by the standalone TLS server, not by the local demo fixture.
// These initial limits need deployment measurements, especially for shared NATs.
type RPCAdmission struct {
	service       *Service
	ips, accounts *requestLimiter
}

type requestPolicy struct {
	rate, burst      float64
	concurrent, keys int
	idle             time.Duration
}

type requestBucket struct {
	tokens       float64
	refill, seen time.Time
	active       int
}

type requestLimiter struct {
	mu      sync.Mutex
	policy  requestPolicy
	now     func() time.Time
	buckets map[string]*requestBucket
}

func newRequestLimiter(policy requestPolicy, now func() time.Time) *requestLimiter {
	return &requestLimiter{policy: policy, now: now, buckets: make(map[string]*requestBucket)}
}

func NewRPCAdmission(service *Service) (*RPCAdmission, error) {
	if service == nil || service.verifier == nil {
		return nil, errors.New("verified identity required for RPC admission")
	}
	return &RPCAdmission{
		service:  service,
		ips:      newRequestLimiter(requestPolicy{rate: 60, burst: 120, concurrent: 64, keys: 4096, idle: 10 * time.Minute}, time.Now),
		accounts: newRequestLimiter(requestPolicy{rate: 20, burst: 40, concurrent: 8, keys: 4096, idle: 10 * time.Minute}, time.Now),
	}, nil
}

func (l *requestLimiter) acquire(key string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= l.policy.keys {
			// Only expired, inactive entries may be replaced. Rotating keys
			// cannot reset a recent rate budget or evict a live reservation.
			for k, candidate := range l.buckets {
				if candidate.active == 0 && now.Sub(candidate.seen) >= l.policy.idle {
					delete(l.buckets, k)
				}
			}
		}
		if len(l.buckets) >= l.policy.keys {
			return nil, status.Error(codes.ResourceExhausted, "RPC admission registry full")
		}
		b = &requestBucket{tokens: l.policy.burst, refill: now, seen: now}
		l.buckets[key] = b
	}
	if now.After(b.refill) {
		b.tokens = min(l.policy.burst, b.tokens+now.Sub(b.refill).Seconds()*l.policy.rate)
		b.refill = now
	}
	if now.After(b.seen) {
		b.seen = now
	}
	if b.tokens < 1 || b.active >= l.policy.concurrent {
		return nil, status.Error(codes.ResourceExhausted, "RPC admission limit exceeded")
	}
	b.tokens--
	b.active++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			b.active--
			if now := l.now(); now.After(b.seen) {
				b.seen = now
			}
		})
	}, nil
}

// socketIP deliberately ignores forwarding metadata and source ports. Trusting
// a proxy requires a separate authenticated transport/address design.
func socketIP(ctx context.Context) (string, error) {
	p, ok := peer.FromContext(ctx)
	if !ok || p == nil {
		return "", status.Error(codes.Unavailable, "TCP peer required")
	}
	tcp, ok := p.Addr.(*net.TCPAddr)
	if !ok || tcp == nil {
		return "", status.Error(codes.Unavailable, "TCP peer required")
	}
	ip, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return "", status.Error(codes.Unavailable, "TCP peer required")
	}
	return ip.Unmap().String(), nil
}

func (a *RPCAdmission) acquire(ctx context.Context) (func(), error) {
	ip, err := socketIP(ctx)
	if err != nil {
		return nil, err
	}
	releaseIP, err := a.ips.acquire(ip)
	if err != nil {
		return nil, err
	}
	// Charge the IP before JWT verification, including invalid credentials.
	// Account keys always come from a verified subject, never client headers.
	subject, _, err := a.service.access(ctx)
	if err != nil {
		releaseIP()
		return nil, err
	}
	releaseAccount, err := a.accounts.acquire(subject)
	if err != nil {
		releaseIP()
		return nil, err
	}
	return func() { releaseAccount(); releaseIP() }, nil
}

func (a *RPCAdmission) Unary(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	release, err := a.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return handler(ctx, req)
}

func (a *RPCAdmission) Stream(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	release, err := a.acquire(stream.Context())
	if err != nil {
		return err
	}
	defer release()
	return handler(srv, stream)
}
