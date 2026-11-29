package storage

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"appljamkit/backend/internal/storage/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrInvalid  = errors.New("invalid durable operation")
	ErrNotFound = errors.New("saved room not found")
	ErrConflict = errors.New("durable revision conflict")
	ErrLimit    = errors.New("saved room limit reached")
)

const MaxSavedRooms = 64

type Account struct {
	ID                  pgtype.UUID
	CreatedAt           time.Time
	Theme               string
	PreferencesRevision int64
	ParticipantID       string
}
type SavedRoom struct {
	ID                    pgtype.UUID
	Name                  string
	CollaborativePlayback bool
	Revision              int64
}
type preferencesSettings struct {
	Theme string `json:"theme"`
}
type roomSettings struct {
	CollaborativePlayback bool `json:"collaborative_playback"`
}

func newUUID() (pgtype.UUID, error) {
	var id pgtype.UUID
	if _, err := rand.Read(id.Bytes[:]); err != nil {
		return id, err
	}
	id.Bytes[6] = (id.Bytes[6] & 0x0f) | 0x40
	id.Bytes[8] = (id.Bytes[8] & 0x3f) | 0x80
	id.Valid = true
	return id, nil
}

// withUser serializes personal mutations on the durable user row. The room
// actor never calls it. In particular, this makes a quota check plus insert
// atomic across simultaneous devices without locking a live room.
func withUser[T any](ctx context.Context, s *Store, subject string, operation func(*db.Queries, db.User) (T, error)) (T, error) {
	var zero T
	if subject == "" || len(subject) > 128 || !utf8.ValidString(subject) || strings.ContainsRune(subject, 0) {
		return zero, ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	id, err := newUUID()
	if err != nil {
		return zero, err
	}
	queries := db.New(tx)
	user, err := queries.EnsureUser(ctx, db.EnsureUserParams{ID: id, IdentitySubject: subject})
	if err != nil {
		return zero, err
	}
	result, err := operation(queries, user)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	return result, nil
}
func accountFrom(user db.User, preferences db.Preference) (Account, error) {
	var settings preferencesSettings
	if err := json.Unmarshal(preferences.Settings, &settings); err != nil {
		return Account{}, err
	}
	if settings.Theme == "" {
		settings.Theme = "system"
	}
	if !validTheme(settings.Theme) {
		return Account{}, errors.New("invalid stored preference theme")
	}
	return Account{ID: user.ID, ParticipantID: user.IdentitySubject, CreatedAt: user.CreatedAt.Time, Theme: settings.Theme, PreferencesRevision: preferences.Revision}, nil
}
func validTheme(theme string) bool { return theme == "system" || theme == "light" || theme == "dark" }
func savedRoomFrom(row db.SavedRoom) (SavedRoom, error) {
	var settings roomSettings
	if err := json.Unmarshal(row.Settings, &settings); err != nil {
		return SavedRoom{}, err
	}
	return SavedRoom{ID: row.ID, Name: row.Name, CollaborativePlayback: settings.CollaborativePlayback, Revision: row.Revision}, nil
}
func validRevision(revision int64) bool { return revision > 0 && revision < math.MaxInt64 }

func (s *Store) GetAccount(ctx context.Context, subject string) (Account, error) {
	return withUser(ctx, s, subject, func(q *db.Queries, user db.User) (Account, error) {
		preferences, err := q.EnsurePreferences(ctx, user.ID)
		if err != nil {
			return Account{}, err
		}
		return accountFrom(user, preferences)
	})
}
func (s *Store) UpdatePreferences(ctx context.Context, subject, theme string, expected int64) (Account, error) {
	if !validTheme(theme) || !validRevision(expected) {
		return Account{}, ErrInvalid
	}
	return withUser(ctx, s, subject, func(q *db.Queries, user db.User) (Account, error) {
		if _, err := q.EnsurePreferences(ctx, user.ID); err != nil {
			return Account{}, err
		}
		settings, err := json.Marshal(preferencesSettings{theme})
		if err != nil {
			return Account{}, err
		}
		preferences, err := q.UpdatePreferences(ctx, db.UpdatePreferencesParams{UserID: user.ID, Settings: settings, Revision: expected})
		if errors.Is(err, pgx.ErrNoRows) {
			return Account{}, ErrConflict
		}
		if err != nil {
			return Account{}, err
		}
		return accountFrom(user, preferences)
	})
}
func (s *Store) GetSavedRoom(ctx context.Context, subject string, id pgtype.UUID) (SavedRoom, error) {
	if !id.Valid {
		return SavedRoom{}, ErrInvalid
	}
	return withUser(ctx, s, subject, func(q *db.Queries, user db.User) (SavedRoom, error) {
		row, err := q.GetOwnedSavedRoom(ctx, db.GetOwnedSavedRoomParams{ID: id, OwnerID: user.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedRoom{}, ErrNotFound
		}
		if err != nil {
			return SavedRoom{}, err
		}
		return savedRoomFrom(row)
	})
}
func (s *Store) ListSavedRooms(ctx context.Context, subject string) ([]SavedRoom, error) {
	return withUser(ctx, s, subject, func(q *db.Queries, user db.User) ([]SavedRoom, error) {
		rows, err := q.ListOwnedSavedRooms(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		rooms := make([]SavedRoom, 0, len(rows))
		for _, row := range rows {
			room, err := savedRoomFrom(row)
			if err != nil {
				return nil, err
			}
			rooms = append(rooms, room)
		}
		return rooms, nil
	})
}
func (s *Store) SaveRoom(ctx context.Context, subject string, id pgtype.UUID, name string, collaborative bool, expected int64) (SavedRoom, error) {
	if !id.Valid || len(name) > 160 || strings.TrimSpace(name) == "" || !utf8.ValidString(name) || strings.ContainsRune(name, 0) || expected < 0 || expected == math.MaxInt64 {
		return SavedRoom{}, ErrInvalid
	}
	return withUser(ctx, s, subject, func(q *db.Queries, user db.User) (SavedRoom, error) {
		row, err := q.GetOwnedSavedRoom(ctx, db.GetOwnedSavedRoomParams{ID: id, OwnerID: user.ID})
		if err == nil {
			existing, err := savedRoomFrom(row)
			if err != nil {
				return SavedRoom{}, err
			}
			if expected == 0 {
				if existing.Name == name && existing.CollaborativePlayback == collaborative {
					return existing, nil
				}
				return SavedRoom{}, ErrConflict
			}
			settings, err := json.Marshal(roomSettings{collaborative})
			if err != nil {
				return SavedRoom{}, err
			}
			row, err = q.UpdateOwnedSavedRoom(ctx, db.UpdateOwnedSavedRoomParams{ID: id, OwnerID: user.ID, Name: name, Settings: settings, Revision: expected})
			if errors.Is(err, pgx.ErrNoRows) {
				return SavedRoom{}, ErrConflict
			}
			if err != nil {
				return SavedRoom{}, err
			}
			return savedRoomFrom(row)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return SavedRoom{}, err
		}
		if expected != 0 {
			return SavedRoom{}, ErrNotFound
		}
		count, err := q.CountSavedRoomsByOwner(ctx, user.ID)
		if err != nil {
			return SavedRoom{}, err
		}
		if count >= MaxSavedRooms {
			return SavedRoom{}, ErrLimit
		}
		settings, err := json.Marshal(roomSettings{collaborative})
		if err != nil {
			return SavedRoom{}, err
		}
		row, err = q.CreateSavedRoom(ctx, db.CreateSavedRoomParams{ID: id, OwnerID: user.ID, Name: name, Settings: settings})
		// A UUID owned by someone else is indistinguishable from a missing definition.
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedRoom{}, ErrNotFound
		}
		if err != nil {
			return SavedRoom{}, err
		}
		return savedRoomFrom(row)
	})
}
func (s *Store) DeleteSavedRoom(ctx context.Context, subject string, id pgtype.UUID, expected int64) error {
	if !id.Valid || !validRevision(expected) {
		return ErrInvalid
	}
	_, err := withUser(ctx, s, subject, func(q *db.Queries, user db.User) (struct{}, error) {
		if _, err := q.GetOwnedSavedRoom(ctx, db.GetOwnedSavedRoomParams{ID: id, OwnerID: user.ID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return struct{}{}, ErrNotFound
			}
			return struct{}{}, err
		}
		affected, err := q.DeleteOwnedSavedRoom(ctx, db.DeleteOwnedSavedRoomParams{ID: id, OwnerID: user.ID, Revision: expected})
		if err != nil {
			return struct{}{}, err
		}
		if affected != 1 {
			return struct{}{}, ErrConflict
		}
		return struct{}{}, nil
	})
	return err
}
