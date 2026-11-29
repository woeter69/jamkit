// loadtest generates a bounded, local gRPC fan-out workload against a running
// appljamkit server. It requires a development signing key and is not a public
// authentication or benchmarking service.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"sync"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/clientstate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

type options struct {
	addr, cert, signingKey, issuer, audience string
	rooms, participants, operations, probes  int
	timeout                                  time.Duration
	interval                                 time.Duration
}

type report struct {
	Rooms               int     `json:"rooms"`
	ParticipantsPerRoom int     `json:"participants_per_room"`
	Connections         int     `json:"connections"`
	QueueOperations     int     `json:"queue_operations"`
	Deliveries          int     `json:"deliveries"`
	DurationMillis      int64   `json:"duration_millis"`
	OperationsPerSecond float64 `json:"operations_per_second"`
	FanoutP50Micros     int64   `json:"fanout_p50_micros"`
	FanoutP95Micros     int64   `json:"fanout_p95_micros"`
	FanoutP99Micros     int64   `json:"fanout_p99_micros"`
	ClockProbes         int     `json:"clock_probes"`
	EventIntervalMillis int64   `json:"event_interval_millis"`
	ClockRTTP50Micros   int64   `json:"clock_rtt_p50_micros"`
	ClockRTTP95Micros   int64   `json:"clock_rtt_p95_micros"`
	ClockRTTP99Micros   int64   `json:"clock_rtt_p99_micros"`
}

func main() {
	var o options
	flag.StringVar(&o.addr, "addr", "127.0.0.1:7443", "server gRPC address")
	flag.StringVar(&o.cert, "ca", "", "trusted server certificate PEM")
	flag.StringVar(&o.signingKey, "signing-key", "", "local development Ed25519 key PEM")
	flag.StringVar(&o.issuer, "issuer", "appljamkit", "JWT issuer")
	flag.StringVar(&o.audience, "audience", "jamkit-client", "JWT audience")
	flag.IntVar(&o.rooms, "rooms", 1, "rooms to create")
	flag.IntVar(&o.participants, "participants", 8, "connections per room")
	flag.IntVar(&o.operations, "operations", 100, "sequential queue moves per room")
	flag.IntVar(&o.probes, "probes", 10, "clock probes per connection before queue workload")
	flag.DurationVar(&o.timeout, "timeout", 2*time.Minute, "overall timeout; maximum four minutes")
	flag.DurationVar(&o.interval, "event-interval", 50*time.Millisecond, "pause between requests per stream; zero deliberately tests overload")
	flag.Parse()
	if err := validate(o); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	result, err := run(ctx, o)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}

func validate(o options) error {
	if o.addr == "" || o.cert == "" || o.signingKey == "" || o.issuer == "" || o.audience == "" || o.rooms < 1 || o.rooms > 128 || o.participants < 1 || o.participants > 32 || o.operations < 1 || o.operations > 10000 || o.probes < 0 || o.probes > 1000 || o.timeout <= 0 || o.timeout > 4*time.Minute || o.interval < 0 || o.rooms*o.participants > 512 {
		return errors.New("require -ca and -signing-key; rooms 1-128, participants 1-32, operations 1-10000, probes 0-1000, timeout at most four minutes, nonnegative event interval, at most 512 streams")
	}
	return nil
}

type queueDelivery struct {
	version uint64
	at      time.Time
}
type clockReply struct {
	sent int64
	at   time.Time
}
type peer struct {
	binding clientstate.Binding
	origin  time.Time
	id      string
	conn    *grpc.ClientConn
	client  pb.JamServiceClient
	ctx     context.Context
	stream  grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent]
	queue   chan queueDelivery
	clock   chan clockReply
	errors  chan error
}
type testRoom struct {
	id      string
	peers   []*peer
	version uint64
}

func run(parent context.Context, o options) (report, error) {
	if err := validate(o); err != nil {
		return report{}, err
	}
	cert, err := os.ReadFile(o.cert)
	if err != nil {
		return report{}, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cert) {
		return report{}, errors.New("invalid trusted certificate")
	}
	key, err := auth.ReadPrivateKey(o.signingKey)
	if err != nil {
		return report{}, err
	}
	issuer, err := auth.NewIssuer(key, o.issuer, o.audience)
	if err != nil {
		return report{}, err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var all []*peer
	defer func() {
		for _, p := range all {
			_ = p.conn.Close()
		}
	}()
	newPeer := func(roomIndex, peerIndex int) (*peer, error) {
		id := fmt.Sprintf("load-r%d-p%d", roomIndex, peerIndex)
		token, err := issuer.Issue(id, time.Now(), 5*time.Minute)
		if err != nil {
			return nil, err
		}
		conn, err := grpc.NewClient(o.addr, grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(pool, "")), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<10), grpc.MaxCallSendMsgSize(64<<10)))
		if err != nil {
			return nil, err
		}
		p := &peer{origin: time.Now(), id: id, conn: conn, client: pb.NewJamServiceClient(conn), ctx: metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token), queue: make(chan queueDelivery, 1), clock: make(chan clockReply, 1), errors: make(chan error, 1)}
		all = append(all, p)
		return p, nil
	}
	rooms := make([]testRoom, 0, o.rooms)
	for i := 0; i < o.rooms; i++ {
		host, err := newPeer(i, 0)
		if err != nil {
			return report{}, err
		}
		created, err := host.client.CreateRoom(host.ctx, &pb.CreateRoomRequest{Name: fmt.Sprintf("Load %d", i)})
		if err != nil {
			return report{}, fmt.Errorf("create room %d: %w", i, err)
		}
		r := testRoom{id: created.GetRoomId(), peers: []*peer{host}}
		if err := host.connect(r.id); err != nil {
			return report{}, err
		}
		for j := 1; j < o.participants; j++ {
			p, err := newPeer(i, j)
			if err != nil {
				return report{}, err
			}
			if _, err := p.client.JoinRoom(p.ctx, &pb.JoinRoomRequest{InviteCode: created.GetInviteCode()}); err != nil {
				return report{}, fmt.Errorf("join room %d peer %d: %w", i, j, err)
			}
			if err := p.connect(r.id); err != nil {
				return report{}, err
			}
			r.peers = append(r.peers, p)
		}
		state, err := host.client.GetRoomState(host.ctx, &pb.GetRoomStateRequest{RoomId: r.id})
		if err != nil {
			return report{}, err
		}
		if len(state.GetParticipantIds()) != o.participants {
			return report{}, fmt.Errorf("room %d has %d participants, expected %d", i, len(state.GetParticipantIds()), o.participants)
		}
		r.version = state.GetStateVersion()
		rooms = append(rooms, r)
	}
	probeValues, err := runProbes(ctx, cancel, all, o.probes, o.interval)
	if err != nil {
		return report{}, err
	}
	// Seed a one-item queue and consume every delivery before timing begins.
	for i := range rooms {
		r := &rooms[i]
		if err := r.peers[0].send(&pb.ClientEvent{RequestId: "seed", ExpectedStateVersion: r.version, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "item", Provider: "demo", TrackId: "tone"}}}}); err != nil {
			return report{}, err
		}
		for _, p := range r.peers {
			delivery, err := p.awaitQueue(ctx)
			if err != nil {
				return report{}, err
			}
			r.version = delivery.version
		}
	}
	started := time.Now()
	results := make(chan []time.Duration, o.rooms)
	errCh := make(chan error, o.rooms)
	var wg sync.WaitGroup
	for i := range rooms {
		wg.Add(1)
		go func(r *testRoom) {
			defer wg.Done()
			values, err := exerciseRoom(ctx, r, o.operations, o.interval)
			if err != nil {
				errCh <- err
				cancel()
				return
			}
			results <- values
		}(&rooms[i])
	}
	wg.Wait()
	close(results)
	close(errCh)
	if err := <-errCh; err != nil {
		return report{}, err
	}
	elapsed := time.Since(started)
	var values []time.Duration
	for sample := range results {
		values = append(values, sample...)
	}
	if len(values) != o.rooms*o.operations {
		return report{}, errors.New("incomplete load samples")
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	result := report{Rooms: o.rooms, ParticipantsPerRoom: o.participants, Connections: len(all), QueueOperations: len(values), Deliveries: len(values) * o.participants, DurationMillis: elapsed.Milliseconds(), OperationsPerSecond: float64(len(values)) / elapsed.Seconds(), FanoutP50Micros: percentile(values, 50), FanoutP95Micros: percentile(values, 95), FanoutP99Micros: percentile(values, 99), ClockProbes: len(probeValues), EventIntervalMillis: o.interval.Milliseconds()}
	if len(probeValues) > 0 {
		result.ClockRTTP50Micros, result.ClockRTTP95Micros, result.ClockRTTP99Micros = percentile(probeValues, 50), percentile(probeValues, 95), percentile(probeValues, 99)
	}
	return result, nil
}

func percentile(sorted []time.Duration, p int) int64 {
	return sorted[(len(sorted)*p+99)/100-1].Microseconds()
}

func runProbes(ctx context.Context, cancel context.CancelFunc, peers []*peer, count int, interval time.Duration) ([]time.Duration, error) {
	if count == 0 {
		return nil, nil
	}
	results := make(chan []time.Duration, len(peers))
	errs := make(chan error, len(peers))
	var wg sync.WaitGroup
	for _, p := range peers {
		wg.Add(1)
		go func(p *peer) {
			defer wg.Done()
			values := make([]time.Duration, 0, count)
			for i := 0; i < count; i++ {
				if i > 0 {
					if err := waitInterval(ctx, interval); err != nil {
						errs <- err
						cancel()
						return
					}
				}
				start := time.Now()
				sent := int64(time.Since(p.origin))
				if err := p.send(&pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ClientSendElapsedNanos: sent, ProbeId: uint64(i + 1)}}}); err != nil {
					errs <- err
					cancel()
					return
				}
				select {
				case reply := <-p.clock:
					if reply.sent != sent {
						errs <- errors.New("unexpected clock reply")
						cancel()
						return
					}
					values = append(values, reply.at.Sub(start))
				case err := <-p.errors:
					errs <- err
					cancel()
					return
				case <-ctx.Done():
					errs <- ctx.Err()
					return
				}
			}
			results <- values
		}(p)
	}
	wg.Wait()
	close(results)
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	values := make([]time.Duration, 0, len(peers)*count)
	for batch := range results {
		values = append(values, batch...)
	}
	if len(values) != len(peers)*count {
		return nil, errors.New("incomplete clock probes")
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values, nil
}

func (p *peer) connect(roomID string) error {
	stream, err := p.client.Connect(p.ctx)
	if err != nil {
		return err
	}
	p.stream = stream
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: roomID, ParticipantId: p.id, UseElapsedTime: true}}}); err != nil {
		return err
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if _, err := p.binding.Apply(first); err != nil {
		return err
	}
	if first.GetSnapshot() == nil {
		return errors.New("first stream event was not a snapshot")
	}
	complete, err := stream.Recv()
	if err != nil {
		return err
	}
	if _, err := p.binding.Apply(complete); err != nil {
		return err
	}
	if p.binding.Recovering {
		return clientstate.ErrRecovery
	}
	go p.read()
	return nil
}

func (p *peer) read() {
	for {
		e, err := p.stream.Recv()
		if err != nil {
			select {
			case p.errors <- err:
			default:
			}
			return
		}
		applied, err := p.binding.Apply(e)
		if err != nil {
			select {
			case p.errors <- err:
			default:
			}
			return
		}
		if !applied {
			continue
		}
		if e.GetError() != nil {
			select {
			case p.errors <- fmt.Errorf("room error: %s", e.GetError().GetMessage()):
			default:
			}
			return
		}
		if e.GetQueue() != nil {
			select {
			case p.queue <- queueDelivery{version: e.GetStateVersion(), at: time.Now()}:
			case <-p.ctx.Done():
				return
			}
		}
		if e.GetClockReply() != nil {
			select {
			case p.clock <- clockReply{sent: e.GetClockReply().GetClientSendElapsedNanos(), at: time.Now()}:
			case <-p.ctx.Done():
				return
			}
		}
	}
}

func (p *peer) awaitQueue(ctx context.Context) (queueDelivery, error) {
	select {
	case e := <-p.queue:
		return e, nil
	case err := <-p.errors:
		return queueDelivery{}, err
	case <-ctx.Done():
		return queueDelivery{}, ctx.Err()
	}
}

func exerciseRoom(ctx context.Context, r *testRoom, operations int, interval time.Duration) ([]time.Duration, error) {
	values := make([]time.Duration, 0, operations)
	for i := 0; i < operations; i++ {
		if i > 0 {
			if err := waitInterval(ctx, interval); err != nil {
				return nil, err
			}
		}
		start := time.Now()
		request := &pb.ClientEvent{RequestId: fmt.Sprintf("move-%d", i), ExpectedStateVersion: r.version, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_MOVE, ItemId: "item", Position: 0}}}
		if err := r.peers[0].send(request); err != nil {
			return nil, err
		}
		var latest time.Time
		var nextVersion uint64
		for _, p := range r.peers {
			delivery, err := p.awaitQueue(ctx)
			if err != nil {
				return nil, err
			}
			if nextVersion != 0 && delivery.version != nextVersion {
				return nil, errors.New("inconsistent queue event version")
			}
			nextVersion = delivery.version
			if delivery.at.After(latest) {
				latest = delivery.at
			}
		}
		r.version = nextVersion
		values = append(values, latest.Sub(start))
	}
	return values, nil
}

func waitInterval(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return nil
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *peer) send(event *pb.ClientEvent) error {
	if err := p.binding.Stamp(event); err != nil {
		return err
	}
	return p.stream.Send(event)
}
