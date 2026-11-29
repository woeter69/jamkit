package room

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/syncengine"
)

var (
	ErrClosed         = errors.New("room closed")
	ErrBusy           = errors.New("room inbound queue full")
	ErrForbidden      = errors.New("participant cannot control playback")
	ErrStale          = errors.New("stale state version")
	ErrDuplicate      = errors.New("duplicate request")
	ErrFull           = errors.New("room participant limit reached")
	ErrInvalidState   = errors.New("invalid playback state")
	ErrInvalidCommand = errors.New("invalid command")
	ErrReplaced       = errors.New("connection replaced")
	ErrSlowConsumer   = errors.New("slow client disconnected")
	ErrRemoved        = errors.New("participant removed")
	ErrInvalidDrift   = errors.New("invalid drift report")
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
	PermissionsChanged
	RoomEnded
)

type Event struct {
	SessionID             string
	Kind                  EventKind
	Sequence, Version     uint64
	Participant, TrackID  string
	Start                 time.Time
	Queue                 []queue.Item
	Playback              playback.State
	CollaborativePlayback bool
}

type Snapshot struct {
	ID, HostID, SessionID, Name string
	Participants                []string
	Playback                    playback.State
	Queue                       []queue.Item
	CollaborativePlayback       bool
	Sequence, Version           uint64
	LastActivity                time.Time
}

type Config struct {
	Name                                                              string
	InboundCapacity, OutboundCapacity, MaxParticipants, RequestWindow int
	LeadTime, ReadinessTimeout                                        time.Duration
	IdleTimeout                                                       time.Duration
	MaxQueueItems                                                     int
	CollaborativePlayback                                             bool
	Now                                                               func() time.Time
	After                                                             func(time.Duration) <-chan time.Time
}

type Room struct {
	id, host, sessionID string
	config              Config
	in                  chan command
	done                chan struct{}
}

type command struct {
	kind                             string
	id, track, request               string
	queueItemID                      string
	autoAdvance                      bool
	version                          uint64
	session                          uint64
	position                         time.Duration
	takeover, enabled                bool
	mutation                         queue.Mutation
	reportedMillis, uncertaintyNanos int64
	canSeek                          bool
	observed                         time.Time
	timestamped                      bool
	response                         chan result
}
type result struct {
	snapshot   Snapshot
	events     <-chan Event
	err        error
	assessment syncengine.Assessment
	session    uint64
	connection *sessionState
}

func New(ctx context.Context, id, host string, cfg Config) (*Room, error) {
	if id == "" || host == "" || len(id) > 128 || len(host) > 128 || !utf8.ValidString(id) || !utf8.ValidString(host) {
		return nil, errors.New("room and host IDs must contain 1-128 UTF-8 bytes")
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
	var sessionBytes [16]byte
	if _, err := rand.Read(sessionBytes[:]); err != nil {
		return nil, err
	}
	r := &Room{id: id, host: host, sessionID: hex.EncodeToString(sessionBytes[:]), config: cfg, in: make(chan command, cfg.InboundCapacity), done: make(chan struct{})}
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
		// A terminal command may have queued its result before closing Done.
		select {
		case out := <-c.response:
			return out
		default:
			return result{err: ErrClosed}
		}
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
	sessions := map[string]uint64{}
	connections := map[string]*sessionState{}
	var nextSession uint64
	required := map[string]bool{}
	ready := map[string]bool{}
	policies := map[string]*syncengine.Policy{}
	type requestKey struct{ participant, request string }
	seen := map[requestKey]struct{}{}
	seenOrder := make([]requestKey, 0, r.config.RequestWindow)
	state := playback.State{}
	queueState := queue.New(r.config.MaxQueueItems)
	collaborative := r.config.CollaborativePlayback
	host := r.host
	hostSeen := false
	var version, sequence uint64
	var timeout <-chan time.Time
	var playingTimeout <-chan time.Time
	var endTimeout <-chan time.Time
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
		return Snapshot{Name: r.config.Name, ID: r.id, SessionID: r.sessionID, HostID: host, Participants: ids, Playback: state, Queue: queueState.Snapshot(), CollaborativePlayback: collaborative, Version: version, Sequence: sequence, LastActivity: lastActivity}
	}
	broadcast := func(kind EventKind, participant string) {
		type notice struct {
			kind        EventKind
			participant string
		}
		pending := []notice{{kind, participant}}
		for len(pending) > 0 {
			next := pending[0]
			pending = pending[1:]
			sequence++
			e := Event{SessionID: r.sessionID, Kind: next.kind, Sequence: sequence, Version: version, Participant: next.participant, TrackID: state.TrackID, Start: state.ScheduledStartTime, Playback: state, CollaborativePlayback: collaborative}
			if next.kind == QueueChanged {
				e.Queue = queueState.Snapshot()
			}
			ids := snapshot().Participants
			for _, id := range ids {
				outbound := participants[id]
				select {
				case outbound <- e:
				default:
					close(outbound)
					connections[id].close(ErrSlowConsumer)
					delete(connections, id)
					delete(participants, id)
					delete(ready, id)
					delete(required, id)
					delete(policies, id)
					delete(sessions, id)
					version++
					pending = append(pending, notice{Left, id})
				}
			}
			if _, present := participants[host]; !present && len(participants) > 0 && hostSeen {
				host = snapshot().Participants[0]
				version++
				pending = append(pending, notice{HostChanged, host})
			}
		}
	}
	markSeen := func(request requestKey) {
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
		timeout = nil
		if len(ready) == 0 {
			version++
			state.Status = playback.Paused
			state.PreparationFailure = "No participant was ready before the preparation deadline"
			state.Version = version
			state.ScheduledStartTime = time.Time{}
			state.ReferenceServerTime = r.config.Now()
			broadcast(PlaybackUpdated, "")
			return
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
	beginPreparation := func(target playback.State) {
		version++
		target.Status = playback.Preparing
		target.Generation = state.Generation + 1
		target.Version = version
		target.ReferenceServerTime = time.Time{}
		target.ScheduledStartTime = time.Time{}
		target.PreparationFailure = ""
		target.CompletionReason = ""
		state = target
		playingTimeout = nil
		endTimeout = nil
		ready = map[string]bool{}
		required = map[string]bool{}
		for id := range participants {
			required[id] = true
		}
		timeout = r.config.After(r.config.ReadinessTimeout)
		broadcast(Prepare, "")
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

			for id, outbound := range participants {
				close(outbound)
				connections[id].close(ErrClosed)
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
				if state.Duration > 0 {
					remaining := state.Duration - state.ExpectedPosition(r.config.Now())
					endTimeout = r.config.After(max(remaining, 0))
				}
				broadcast(PlaybackUpdated, "")
				updateIdle()
			}
		case <-endTimeout:
			endTimeout = nil
			if state.Status != playback.Playing || state.Duration <= 0 {
				continue
			}
			now := r.config.Now()
			deadline := state.ReferenceServerTime.Add(state.Duration - state.Position)
			if now.Before(deadline) {
				endTimeout = r.config.After(deadline.Sub(now))
				continue
			}
			state.Status = playback.Ended
			state.Position = state.Duration
			state.ReferenceServerTime = deadline
			state.CompletionReason = "Track completed"
			// The entry may have been removed while playing. Its ID cannot be
			// reused while selected, so this never consumes a replacement.
			_, removed := queueState.Find(state.QueueItemID)
			removed = removed && state.QueueItemID != ""
			if removed {
				_ = queueState.Apply(host, queue.Mutation{Action: queue.Remove, ItemID: state.QueueItemID})
			}
			var next *playback.State
			if state.AutoAdvance {
				items := queueState.Snapshot()
				switch {
				case len(items) == 0:
					state.CompletionReason = "Queue exhausted"
				case len(participants) == 0:
					state.CompletionReason = "No connected participants"
				case items[0].Provider != "demo":
					state.CompletionReason = "Next provider is unavailable for automatic playback"
				case items[0].DurationMillis == 0:
					state.CompletionReason = "Next demo track has no duration"
				default:
					target, _ := selectPlayback(state, queueState, "", items[0].ID, true)
					next = &target
				}
			}
			version++
			state.Version = version
			broadcast(PlaybackUpdated, "")
			if removed {
				version++
				broadcast(QueueChanged, "")
			}
			if next != nil {
				if len(participants) > 0 {
					beginPreparation(*next)
				} else {
					state.CompletionReason = "No connected participants"
					version++
					state.Version = version
					broadcast(PlaybackUpdated, "")
				}
			}
			updateIdle()
		case c := <-r.in:
			var out result
			if c.session != 0 && sessions[c.id] != c.session {
				c.response <- result{err: ErrReplaced}
				continue
			}
			key := requestKey{c.id, c.request}
			switch c.kind {
			case "join":
				if c.id == "" || len(c.id) > 128 || !utf8.ValidString(c.id) {
					out.err = errors.New("participant ID must contain 1-128 UTF-8 bytes")
				} else if _, exists := participants[c.id]; exists && !c.takeover {
					out.err = fmt.Errorf("participant %s already connected", c.id)
				} else if len(participants) >= r.config.MaxParticipants && participants[c.id] == nil {
					out.err = ErrFull
				} else {
					previous := participants[c.id]
					if previous != nil {
						close(previous)
						connections[c.id].close(ErrReplaced)
					}
					connections[c.id] = &sessionState{done: make(chan struct{})}
					out.connection = connections[c.id]
					ch := make(chan Event, r.config.OutboundCapacity)
					participants[c.id] = ch
					nextSession++
					sessions[c.id] = nextSession
					out.session = nextSession
					policies[c.id] = &syncengine.Policy{}
					if c.id == host {
						hostSeen = true
					}
					out.events = ch
					if previous == nil {
						version++
						broadcast(Joined, c.id)
					}
				}
			case "leave":
				if ch, ok := participants[c.id]; ok {
					close(ch)
					connections[c.id].close(ErrReplaced)
					delete(connections, c.id)
					delete(participants, c.id)
					delete(ready, c.id)
					delete(required, c.id)
					delete(policies, c.id)
					version++
					broadcast(Left, c.id)
					if len(participants) > 0 && len(ready) > 0 && len(ready) >= len(required) {
						schedule()
					}
				}
			case "start":
				if c.id != host && !collaborative {
					out.err = ErrForbidden
				} else if _, connected := participants[c.id]; !connected {
					out.err = ErrForbidden
				} else if _, ok := seen[key]; ok {
					out.err = ErrDuplicate
				} else if c.version != version {
					out.err = ErrStale
				} else if len(c.track) > 256 || len(c.request) > 64 || c.request == "" {
					out.err = errors.New("track and request IDs required")
				} else {
					target, err := selectPlayback(state, queueState, c.track, c.queueItemID, c.autoAdvance)
					if err != nil {
						out.err = err
						break
					}
					markSeen(key)
					if c.track == "" && c.queueItemID == "" && (state.Status == playback.Preparing || state.Status == playback.Scheduled || state.Status == playback.Playing) {
						break
					}
					beginPreparation(target)
				}
			case "ready":
				if _, ok := participants[c.id]; !ok {
					out.err = errors.New("participant not connected")
				} else if c.version != state.Generation || state.Status != playback.Preparing {
					out.err = ErrStale
				} else {
					if !required[c.id] {
						break
					}
					ready[c.id] = true
					if len(ready) > 0 && len(ready) >= len(required) {
						schedule()
					}
				}
			case "queue":
				if _, connected := participants[c.id]; !connected {
					out.err = ErrForbidden
				} else if _, duplicate := seen[key]; duplicate {
					out.err = ErrDuplicate
				} else if c.version != version {
					out.err = ErrStale
				} else if c.request == "" || len(c.request) > 64 {
					out.err = queue.ErrInvalid
				} else {
					m := c.mutation
					if m.Action == queue.Add && m.Item.ID == state.QueueItemID && state.Status != playback.Ended {
						out.err = queue.ErrDuplicate
						break
					}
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
						markSeen(key)
						version++
						broadcast(QueueChanged, "")
					}
				}
			case "pause", "seek", "transfer", "permissions", "remove", "end":
				_, connected := participants[c.id]
				hostOnly := c.kind == "transfer" || c.kind == "permissions" || c.kind == "remove" || c.kind == "end"
				if !connected || (c.id != host && (hostOnly || !collaborative)) {
					out.err = ErrForbidden
				} else if _, duplicate := seen[key]; duplicate {
					out.err = ErrDuplicate
				} else if c.version != version {
					out.err = ErrStale
				} else if c.request == "" || len(c.request) > 64 {
					out.err = ErrInvalidCommand
				} else {
					switch c.kind {
					case "pause", "seek":
						if state.TrackID == "" || state.Status == playback.Ended {
							out.err = ErrInvalidState
							break
						}
						if c.kind == "seek" && (c.position < 0 || c.position > 24*time.Hour) {
							out.err = ErrInvalidCommand
							break
						}
						markSeen(key)
						if c.kind == "pause" && state.Status == playback.Paused {
							break
						}
						pos := state.ExpectedPosition(r.config.Now())
						nextStatus := playback.Paused
						if c.kind == "seek" {
							pos = c.position
							if state.Duration > 0 {
								pos = min(pos, state.Duration)
							}
							if state.Status != playback.Paused {
								nextStatus = playback.Preparing
							}
						}
						version++
						state.Generation++
						state.Version = version
						state.Position = pos
						state.PreparationFailure = ""
						state.Status = nextStatus
						state.ReferenceServerTime = r.config.Now()
						state.ScheduledStartTime = time.Time{}
						timeout = nil
						playingTimeout = nil
						endTimeout = nil
						state.CompletionReason = ""
						ready = map[string]bool{}
						required = map[string]bool{}
						if nextStatus == playback.Preparing {
							for id := range participants {
								required[id] = true
							}
							timeout = r.config.After(r.config.ReadinessTimeout)
							broadcast(Prepare, "")
						} else {
							broadcast(PlaybackUpdated, "")
						}
					case "transfer", "remove":
						ch := participants[c.track]
						if ch == nil || c.track == c.id {
							out.err = ErrInvalidCommand
							break
						}
						markSeen(key)
						version++
						if c.kind == "transfer" {
							host = c.track
							hostSeen = true
							broadcast(HostChanged, host)
						} else {
							close(ch)
							connections[c.track].close(ErrRemoved)
							delete(connections, c.track)
							delete(participants, c.track)
							delete(ready, c.track)
							delete(required, c.track)
							delete(policies, c.track)
							delete(sessions, c.track)
							broadcast(Left, c.track)
							if len(ready) > 0 && len(ready) >= len(required) {
								schedule()
							}
						}
					case "permissions":
						markSeen(key)
						if collaborative != c.enabled {
							collaborative = c.enabled
							version++
							broadcast(PermissionsChanged, "")
						}
					case "end":
						markSeen(key)
						version++
						broadcast(RoomEnded, c.id)
						out.snapshot = snapshot()
						c.response <- out
						idleTimer.Stop()
						for id, ch := range participants {
							close(ch)
							connections[id].close(ErrClosed)
						}
						return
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
					observed := now
					if c.timestamped {
						observed = c.observed
						// Reject stale/future observations before updating correction policy.
						futureTolerance := min(time.Duration(c.uncertaintyNanos), 50*time.Millisecond)
						if observed.UnixNano() < 0 || now.Sub(observed) > 5*time.Second || observed.After(now.Add(futureTolerance)) || observed.Before(state.ReferenceServerTime) {
							out.err = ErrInvalidDrift
							break
						}
					}
					out.assessment = policies[c.id].Assess(now, state.ExpectedPosition(observed), time.Duration(c.reportedMillis)*time.Millisecond, time.Duration(c.uncertaintyNanos), c.canSeek)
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
