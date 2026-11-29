package queue

import (
	"errors"
	"unicode/utf8"
)

var (
	ErrInvalid   = errors.New("invalid queue mutation")
	ErrFull      = errors.New("queue full")
	ErrNotFound  = errors.New("queue item not found")
	ErrDuplicate = errors.New("duplicate queue item or vote")
)

// Byte and voter budgets keep complete queue snapshots and vote state bounded.
const MaxSnapshotBytes = 48 * 1024
const MaxVotersPerItem = 128

type Action uint8

const (
	Add Action = iota + 1
	Remove
	Move
	Vote
)

type Item struct {
	ID, Provider, TrackID, AddedBy string
	Votes                          int32
	DurationMillis                 int64
}

type Mutation struct {
	Action   Action
	Item     Item
	ItemID   string
	Position int
}

// State is owned by one room actor. It must not be shared with a transport.
type State struct {
	items  []Item
	voters map[string]map[string]struct{}
	max    int
	bytes  int
}

func New(max int) *State {
	if max <= 0 {
		max = 128
	}
	return &State{max: max, voters: make(map[string]map[string]struct{})}
}

func (q *State) Snapshot() []Item { return append([]Item(nil), q.items...) }

func (q *State) Find(id string) (Item, bool) {
	for _, item := range q.items {
		if item.ID == id {
			return item, true
		}
	}
	return Item{}, false
}

func (q *State) Apply(user string, m Mutation) error {
	if user == "" || len(user) > 128 || !utf8.ValidString(user) {
		return ErrInvalid
	}
	switch m.Action {
	case Add:
		item := m.Item
		if item.DurationMillis < 0 || item.DurationMillis > 24*60*60*1000 || (item.DurationMillis != 0 && item.Provider != "demo") {
			return ErrInvalid
		}
		if item.ID == "" || len(item.ID) > 64 || item.Provider == "" || len(item.Provider) > 32 || item.TrackID == "" || len(item.TrackID) > 256 {
			return ErrInvalid
		}
		cost := len(item.ID) + len(item.Provider) + len(item.TrackID) + len(user) + 48
		if len(q.items) >= q.max || q.bytes+cost > MaxSnapshotBytes {
			return ErrFull
		}
		if _, found := q.Find(item.ID); found {
			return ErrDuplicate
		}
		item.AddedBy = user
		item.Votes = 0
		q.bytes += cost
		q.items = append(q.items, item)
		return nil
	case Remove:
		for i, item := range q.items {
			if item.ID == m.ItemID {
				q.bytes -= len(item.ID) + len(item.Provider) + len(item.TrackID) + len(item.AddedBy) + 48
				copy(q.items[i:], q.items[i+1:])
				q.items = q.items[:len(q.items)-1]
				delete(q.voters, item.ID)
				return nil
			}
		}
		return ErrNotFound
	case Move:
		if m.Position < 0 || m.Position >= len(q.items) {
			return ErrInvalid
		}
		index := -1
		for i, item := range q.items {
			if item.ID == m.ItemID {
				index = i
				break
			}
		}
		if index < 0 {
			return ErrNotFound
		}
		item := q.items[index]
		if index < m.Position {
			copy(q.items[index:], q.items[index+1:m.Position+1])
		} else if index > m.Position {
			copy(q.items[m.Position+1:], q.items[m.Position:index])
		}
		q.items[m.Position] = item
		return nil
	case Vote:
		for i, item := range q.items {
			if item.ID != m.ItemID {
				continue
			}
			if q.voters[item.ID] == nil {
				q.voters[item.ID] = make(map[string]struct{})
			}
			if _, voted := q.voters[item.ID][user]; voted {
				return ErrDuplicate
			}
			if len(q.voters[item.ID]) >= MaxVotersPerItem {
				return ErrFull
			}
			q.voters[item.ID][user] = struct{}{}
			q.items[i].Votes++
			return nil
		}
		return ErrNotFound
	default:
		return ErrInvalid
	}
}
