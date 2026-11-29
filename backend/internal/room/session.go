package room

import (
	"context"
	"time"

	"appljamkit/backend/internal/queue"
	"appljamkit/backend/internal/syncengine"
)

// sessionState is written only by the actor. Closing done publishes err to readers.
type sessionState struct {
	done chan struct{}
	err  error
}

func (s *sessionState) close(err error) { s.err = err; close(s.done) }

// Session fences commands and cleanup from connections superseded by Attach.
// Direct Room methods remain useful for deterministic in-process simulations.
type Session struct {
	room       *Room
	id         string
	number     uint64
	connection *sessionState
}

func (r *Room) Attach(ctx context.Context, id string) (*Session, <-chan Event, Snapshot, error) {
	o := r.submit(ctx, command{kind: "join", id: id, takeover: true})
	if o.err != nil {
		return nil, nil, o.snapshot, o.err
	}
	return &Session{r, id, o.session, o.connection}, o.events, o.snapshot, nil
}
func (s *Session) Done() <-chan struct{} { return s.connection.done }

func (s *Session) Err() error {
	select {
	case <-s.Done():
		return s.connection.err
	default:
		return nil
	}
}

func (s *Session) submit(ctx context.Context, c command) result {
	c.id = s.id
	c.session = s.number
	return s.room.submit(ctx, c)
}
func (s *Session) Leave(ctx context.Context) error { return s.submit(ctx, command{kind: "leave"}).err }
func (s *Session) Start(ctx context.Context, track, request string, version uint64) (Snapshot, error) {
	o := s.submit(ctx, command{kind: "start", track: track, request: request, version: version})
	return o.snapshot, o.err
}
func (s *Session) SelectQueue(ctx context.Context, itemID, request string, version uint64, auto bool) (Snapshot, error) {
	if itemID == "" {
		return Snapshot{}, ErrInvalidCommand
	}
	o := s.submit(ctx, command{kind: "start", queueItemID: itemID, request: request, version: version, autoAdvance: auto})
	return o.snapshot, o.err
}

func (s *Session) Ready(ctx context.Context, generation uint64) (Snapshot, error) {
	o := s.submit(ctx, command{kind: "ready", version: generation})
	return o.snapshot, o.err
}
func (s *Session) MutateQueue(ctx context.Context, request string, version uint64, mutation queue.Mutation) (Snapshot, error) {
	o := s.submit(ctx, command{kind: "queue", request: request, version: version, mutation: mutation})
	return o.snapshot, o.err
}
func (s *Session) ReportDrift(ctx context.Context, version uint64, position, uncertainty int64, canSeek bool) (syncengine.Assessment, error) {
	o := s.submit(ctx, command{kind: "drift", version: version, reportedMillis: position, uncertaintyNanos: uncertainty, canSeek: canSeek})
	return o.assessment, o.err
}

// ReportDriftAt compares positions at the observation instant in room elapsed
// time. Receipt time governs correction cooldowns.
func (s *Session) ReportDriftAt(ctx context.Context, version uint64, position, uncertainty int64, canSeek bool, observed time.Time) (syncengine.Assessment, error) {
	o := s.submit(ctx, command{kind: "drift", version: version, reportedMillis: position, uncertaintyNanos: uncertainty, canSeek: canSeek, observed: observed, timestamped: true})
	return o.assessment, o.err
}

func (s *Session) Control(ctx context.Context, action, request string, version uint64, position time.Duration, target string, enabled bool) (Snapshot, error) {
	o := s.submit(ctx, command{kind: action, request: request, version: version, position: position, track: target, enabled: enabled})
	return o.snapshot, o.err
}
func (r *Room) Pause(ctx context.Context, id, request string, version uint64) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "pause", id: id, request: request, version: version})
	return o.snapshot, o.err
}
func (r *Room) Seek(ctx context.Context, id, request string, version uint64, position time.Duration) (Snapshot, error) {
	o := r.submit(ctx, command{kind: "seek", id: id, request: request, version: version, position: position})
	return o.snapshot, o.err
}
