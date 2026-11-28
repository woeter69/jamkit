package room

import (
	"context"
	"errors"
	"fmt"
	"time"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/syncengine"
)

var (
	ErrClosed       = errors.New("room closed")
	ErrBusy         = errors.New("room inbound queue full")
	ErrForbidden    = errors.New("participant cannot control playback")
	ErrStale        = errors.New("stale state version")
	ErrDuplicate    = errors.New("duplicate request")
	ErrFull         = errors.New("room participant limit reached")
	ErrInvalidDrift = errors.New("invalid drift report")
)

type EventKind uint8

const (
	Joined EventKind = iota + 1
	Left
	Prepare
	Scheduled
	HostChanged
	QueueChanged
	PlaybackUpdated
)

type Event struct {
	Kind                 EventKind
	Sequence, Version    uint64
	Participant, TrackID string
	Start                time.Time
	Queue                []queue.Item
	Playback             playback.State
}

type Snapshot struct {
	ID, HostID            string
	Participants          []string
	Playback              playback.State
	Queue                 []queue.Item
	CollaborativePlayback bool
	Sequence, Version     uint64
	LastActivity          time.Time
}

type Config struct {
	InboundCapacity, OutboundCapacity, MaxParticipants, RequestWindow int
	LeadTime, ReadinessTimeout                                        time.Duration
	IdleTimeout                                                       time.Duration
	MaxQueueItems                                                     int
	CollaborativePlayback                                             bool
	Now                                                               func() time.Time
	After                                                             func(time.Duration) <-chan time.Time
}

type Room struct {
	id, host string
	config   Config
	in       chan command
	done     chan struct{}
}

type command struct {
	kind                             string
	id, track, request               string
	version                          uint64
	mutation                         queue.Mutation
	reportedMillis, uncertaintyNanos int64
	canSeek                          bool
	response                         chan result
}
type result struct {
	snapshot   Snapshot
	events     <-chan Event
	err        error
	assessment syncengine.Assessment
}

func New(ctx context.Context, id, host string, cfg Config) (*Room, error) {
	if id == "" || host == "" {
		return nil, errors.New("room and host IDs required")
	}
	if cfg.InboundCapacity <= 0 {
		cfg.InboundCapacity = 64
	}
	if cfg.OutboundCapacity <= 0 {
		cfg.OutboundCapacity = 16
	}
	if cfg.MaxParticipants <= 0 {
		cfg.MaxParticipants = 32
	}
	if cfg.RequestWindow <= 0 {
		cfg.RequestWindow = 1024
	}
	if cfg.LeadTime <= 0 {
		cfg.LeadTime = 500 * time.Millisecond
	}
	if cfg.ReadinessTimeout <= 0 {
		cfg.ReadinessTimeout = 2 * time.Second
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 10 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	r := &Room{id: id, host: host, config: cfg, in: make(chan command, cfg.InboundCapacity), done: make(chan struct{})}
	go r.run(ctx)
	return r, nil
}

func (r *Room) submit(ctx context.Context, c command) result {
	c.response = make(chan result, 1)
	select {
	case <-r.done:
		return result{err: ErrClosed}
	default:
	}
	select {
	case r.in <- c:
	case <-r.done:
		return result{err: ErrClosed}
	case <-ctx.Done():
		return result{err: ctx.Err()}
	default:
		return result{err: ErrBusy}
	}
	select {
	case out := <-c.response:
		return out
	case <-r.done:
		return result{err: ErrClosed}
	case <-ctx.Done():
		return result{err: ctx.Err()}
	}
}

func (r *Room) Join(ctx context.Context, id string) (<-chan Event, Snapshot, error) {
	o := r.submit(ctx, command{kind: "join", id: id})
	return o.events, o.snapshot, o.err
}
func (r *Room) Leave(ctx context.Context, id string) error {
	return r.submit(ctx, command{kind: "leave", id: id}).err
}
func (r *Room) Start(ctx context.Context, id, track, request string, version uint64) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "start", id: id, track: track, request: request, version: version})
	return o.snapshot, o.err
}
func (r *Room) Ready(ctx context.Context, id string, version uint64) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "ready", id: id, version: version})
	return o.snapshot, o.err
}
func (r *Room) MutateQueue(ctx context.Context, id, request string, version uint64, mutation queue.Mutation) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "queue", id: id, request: request, version: version, mutation: mutation})
	return o.snapshot, o.err
}
func (r *Room) ReportDrift(ctx context.Context, id string, playbackVersion uint64, reportedMillis, uncertaintyNanos int64, canSeek bool) (syncengine.Assessment, error) {
	o := r.submit(ctx, command{kind: "drift", id: id, version: playbackVersion, reportedMillis: reportedMillis, uncertaintyNanos: uncertaintyNanos, canSeek: canSeek})
	return o.assessment, o.err
}
func (r *Room) State(ctx context.Context) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "state"})
	return o.snapshot, o.err
}
func (r *Room) Done() <-chan struct{} { return r.done }

func (r *Room) run(ctx context.Context) {
	defer close(r.done)
	participants := map[string]chan Event{}
	ready := map[string]bool{}
	policies := map[string]*syncengine.Policy{}
	seen := map[string]struct{}{}
	seenOrder := make([]string, 0, r.config.RequestWindow)
	state := playback.State{}
	queueState := queue.New(r.config.MaxQueueItems)
	collaborative := r.config.CollaborativePlayback
	host := r.host
	hostSeen := false
	var version, sequence uint64
	var readinessTimer *time.Timer
	var timeout <-chan time.Time
	var playingTimeout <-chan time.Time
	idleTimer := time.NewTimer(r.config.IdleTimeout)
	idleTimeout := idleTimer.C
	occupied := false
	lastActivity := r.config.Now()
	snapshot := func() Snapshot {
		ids := make([]string, 0, len(participants))
		for id := range participants {
			ids = append(ids, id)
		}
		// Stable snapshots make the simulator and clients reproducible.
		sortStrings(ids)
		return Snapshot{ID: r.id, HostID: host, Participants: ids, Playback: state, Queue: queueState.Snapshot(), CollaborativePlayback: collaborative, Version: version, Sequence: sequence, LastActivity: lastActivity}
	}
	broadcast := func(kind EventKind, participant string) {
		for {
			sequence++
			e := Event{Kind: kind, Sequence: sequence, Version: version, Participant: participant, TrackID: state.TrackID, Start: state.ScheduledStartTime}
			if kind == QueueChanged {
				e.Queue = queueState.Snapshot()
			}
			if kind == PlaybackUpdated {
				e.Playback = state
			}
			for id, outbound := range participants {
				select {
				case outbound <- e:
				default:
					close(outbound)
					delete(participants, id)
					delete(ready, id)
					delete(policies, id)
				}
			}
			if _, present := participants[host]; present || len(participants) == 0 || !hostSeen {
				return
			}
			ids := snapshot().Participants
			host = ids[0]
			version++
			kind, participant = HostChanged, host
		}
	}
	markSeen := func(request string) {
		seen[request] = struct{}{}
		seenOrder = append(seenOrder, request)
		if len(seenOrder) > r.config.RequestWindow {
			delete(seen, seenOrder[0])
			seenOrder = seenOrder[1:]
		}
	}
	schedule := func() {
		if state.Status != playback.Preparing {
			return
		}
		if readinessTimer != nil {
			readinessTimer.Stop()
			readinessTimer = nil
			timeout = nil
		}
		version++
		start := r.config.Now().Add(r.config.LeadTime)
		state.Status = playback.Scheduled
		state.ReferenceServerTime = start
		state.ScheduledStartTime = start
		state.Version = version
		playingTimeout = r.config.After(r.config.LeadTime)
		broadcast(Scheduled, "")
	}
	updateIdle := func() {
		current := len(participants) > 0
		if current == occupied {
			return
		}
		occupied = current
		if current {
			idleTimer.Stop()
			idleTimeout = nil
		} else {
			idleTimer.Reset(r.config.IdleTimeout)
			idleTimeout = idleTimer.C
		}
	}
	for {
		select {
		case <-ctx.Done():
			idleTimer.Stop()
			if readinessTimer != nil {
				readinessTimer.Stop()
			}
			for _, outbound := range participants {
				close(outbound)
			}
			return
		case <-timeout:
			schedule()
			updateIdle()
		case <-idleTimeout:
			if len(participants) == 0 {
				return
			}
			updateIdle()
		case <-playingTimeout:
			playingTimeout = nil
			if state.Status == playback.Scheduled {
				version++
				state.Status = playback.Playing
				state.Version = version
				broadcast(PlaybackUpdated, "")
				updateIdle()
			}
		case c := <-r.in:
			var out result
			switch c.kind {
			case "join":
				if c.id == "" {
					out.err = errors.New("participant ID required")
				} else if _, exists := participants[c.id]; exists {
					out.err = fmt.Errorf("participant %s already connected", c.id)
				} else if len(participants) >= r.config.MaxParticipants {
					out.err = ErrFull
				} else {
					ch := make(chan Event, r.config.OutboundCapacity)
					participants[c.id] = ch
					policies[c.id] = &syncengine.Policy{}
					if c.id == host {
						hostSeen = true
					}
					out.events = ch
					version++
					broadcast(Joined, c.id)
				}
			case "leave":
				if ch, ok := participants[c.id]; ok {
					close(ch)
					delete(participants, c.id)
					delete(ready, c.id)
					delete(policies, c.id)
					version++
					broadcast(Left, c.id)
					if len(participants) > 0 && len(ready) == len(participants) {
						schedule()
					}
				}
			case "start":
				if c.id != host && !collaborative {
					out.err = ErrForbidden
				} else if _, connected := participants[c.id]; !connected {
					out.err = ErrForbidden
				} else if c.version != version {
					out.err = ErrStale
				} else if c.track == "" || c.request == "" {
					out.err = errors.New("track and request IDs required")
				} else if _, ok := seen[c.request]; ok {
					out.err = ErrDuplicate
				} else {
					markSeen(c.request)
					version++
					state = playback.State{TrackID: c.track, Status: playback.Preparing, Version: version}
					playingTimeout = nil
					ready = map[string]bool{}
					if readinessTimer != nil {
						readinessTimer.Stop()
					}
					readinessTimer = time.NewTimer(r.config.ReadinessTimeout)
					timeout = readinessTimer.C
					broadcast(Prepare, "")
				}
			case "ready":
				if _, ok := participants[c.id]; !ok {
					out.err = errors.New("participant not connected")
				} else if c.version != state.Version || state.Status != playback.Preparing {
					out.err = ErrStale
				} else {
					ready[c.id] = true
					if len(ready) == len(participants) {
						schedule()
					}
				}
			case "queue":
				if _, connected := participants[c.id]; !connected {
					out.err = ErrForbidden
				} else if c.version != version {
					out.err = ErrStale
				} else if c.request == "" || len(c.request) > 64 {
					out.err = queue.ErrInvalid
				} else if _, duplicate := seen[c.request]; duplicate {
					out.err = ErrDuplicate
				} else {
					m := c.mutation
					switch m.Action {
					case queue.Remove:
						item, found := queueState.Find(m.ItemID)
						if !found {
							out.err = queue.ErrNotFound
						} else if c.id != host && c.id != item.AddedBy {
							out.err = ErrForbidden
						}
					case queue.Move:
						if c.id != host && !collaborative {
							out.err = ErrForbidden
						}
					}
					if out.err == nil {
						out.err = queueState.Apply(c.id, m)
					}
					if out.err == nil {
						markSeen(c.request)
						version++
						broadcast(QueueChanged, "")
					}
				}
			case "drift":
				if _, connected := participants[c.id]; !connected {
					out.err = ErrForbidden
				} else if c.version != state.Version || state.Status != playback.Playing {
					out.err = ErrStale
				} else if c.reportedMillis < 0 || c.reportedMillis > int64((24*time.Hour)/time.Millisecond) || c.uncertaintyNanos < 0 || c.uncertaintyNanos > int64(10*time.Second) {
					out.err = ErrInvalidDrift
				} else {
					now := r.config.Now()
					out.assessment = policies[c.id].Assess(now, state.ExpectedPosition(now), time.Duration(c.reportedMillis)*time.Millisecond, time.Duration(c.uncertaintyNanos), c.canSeek)
				}
			case "state":
			default:
				out.err = errors.New("unknown command")
			}
			out.snapshot = snapshot()
			if out.err == nil && c.kind != "state" {
				lastActivity = r.config.Now()
				out.snapshot.LastActivity = lastActivity
			}
			updateIdle()
			c.response <- out
		}
	}
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
