package transport

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// LibraryService handles durable personal data under the same verified JWT
// identity as JamService. It cannot be enabled with the shared-token demo identity.
type LibraryService struct {
	pb.UnimplementedLibraryServiceServer
	rooms *Service
	store *storage.Store
	slots chan struct{}
}

func NewLibraryServer(rooms *Service, store *storage.Store) (*LibraryService, error) {
	if rooms == nil || rooms.verifier == nil {
		return nil, errors.New("verified identity required for durable data")
	}
	return &LibraryService{rooms: rooms, store: store, slots: make(chan struct{}, 64)}, nil
}
func withLibrary[T any](ctx context.Context, s *LibraryService, operation func(context.Context, string) (T, error)) (T, error) {
	var zero T
	subject, err := s.rooms.identity(ctx)
	if err != nil {
		return zero, err
	}
	if s.store == nil {
		return zero, status.Error(codes.FailedPrecondition, "persistent storage is not configured")
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return zero, status.Error(codes.ResourceExhausted, "durable operation capacity reached")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	result, err := operation(ctx, subject)
	if err != nil {
		return zero, durableError(err)
	}
	return result, nil
}
func durableError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "operation canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "durable operation deadline exceeded")
	case errors.Is(err, storage.ErrInvalid):
		return status.Error(codes.InvalidArgument, "invalid durable operation")
	case errors.Is(err, storage.ErrNotFound):
		return status.Error(codes.NotFound, "saved room not found")
	case errors.Is(err, storage.ErrConflict):
		return status.Error(codes.Aborted, "revision changed; fetch current data before editing")
	case errors.Is(err, storage.ErrLimit):
		return status.Error(codes.ResourceExhausted, "saved room limit reached")
	default:
		if _, ok := status.FromError(err); ok {
			return err
		}
		return status.Error(codes.Unavailable, "durable storage unavailable")
	}
}
func parseSavedID(raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if len(raw) != 36 {
		return id, storage.ErrInvalid
	}
	if err := id.Scan(raw); err != nil || !id.Valid {
		return pgtype.UUID{}, storage.ErrInvalid
	}
	return id, nil
}
func revision(raw uint64, allowCreate bool) (int64, error) {
	if raw >= math.MaxInt64 || (!allowCreate && raw == 0) {
		return 0, storage.ErrInvalid
	}
	return int64(raw), nil
}
func encodeAccount(account storage.Account) *pb.Account {
	theme := pb.Theme_THEME_SYSTEM
	if account.Theme == "light" {
		theme = pb.Theme_THEME_LIGHT
	}
	if account.Theme == "dark" {
		theme = pb.Theme_THEME_DARK
	}
	return &pb.Account{Id: account.ID.String(), ParticipantId: account.ParticipantID, CreatedAtUnixMillis: account.CreatedAt.UnixMilli(), Preferences: &pb.Preferences{Theme: theme}, PreferencesRevision: uint64(account.PreferencesRevision)}
}
func encodeSavedRoom(room storage.SavedRoom) *pb.SavedRoom {
	return &pb.SavedRoom{Id: room.ID.String(), Name: room.Name, CollaborativePlayback: room.CollaborativePlayback, Revision: uint64(room.Revision)}
}
func (s *LibraryService) GetAccount(ctx context.Context, _ *pb.GetAccountRequest) (*pb.GetAccountResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.GetAccountResponse, error) {
		account, err := s.store.GetAccount(ctx, subject)
		if err != nil {
			return nil, err
		}
		return &pb.GetAccountResponse{Account: encodeAccount(account)}, nil
	})
}
func (s *LibraryService) UpdatePreferences(ctx context.Context, req *pb.UpdatePreferencesRequest) (*pb.UpdatePreferencesResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.UpdatePreferencesResponse, error) {
		expected, err := revision(req.GetExpectedRevision(), false)
		if err != nil {
			return nil, err
		}
		var theme string
		switch req.GetPreferences().GetTheme() {
		case pb.Theme_THEME_SYSTEM:
			theme = "system"
		case pb.Theme_THEME_LIGHT:
			theme = "light"
		case pb.Theme_THEME_DARK:
			theme = "dark"
		default:
			return nil, storage.ErrInvalid
		}
		account, err := s.store.UpdatePreferences(ctx, subject, theme, expected)
		if err != nil {
			return nil, err
		}
		return &pb.UpdatePreferencesResponse{Account: encodeAccount(account)}, nil
	})
}
func (s *LibraryService) SaveRoom(ctx context.Context, req *pb.SaveRoomRequest) (*pb.SaveRoomResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.SaveRoomResponse, error) {
		id, err := parseSavedID(req.GetId())
		if err != nil {
			return nil, err
		}
		expected, err := revision(req.GetExpectedRevision(), true)
		if err != nil {
			return nil, err
		}
		room, err := s.store.SaveRoom(ctx, subject, id, req.GetName(), req.GetCollaborativePlayback(), expected)
		if err != nil {
			return nil, err
		}
		return &pb.SaveRoomResponse{Room: encodeSavedRoom(room)}, nil
	})
}
func (s *LibraryService) GetSavedRoom(ctx context.Context, req *pb.GetSavedRoomRequest) (*pb.GetSavedRoomResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.GetSavedRoomResponse, error) {
		id, err := parseSavedID(req.GetId())
		if err != nil {
			return nil, err
		}
		room, err := s.store.GetSavedRoom(ctx, subject, id)
		if err != nil {
			return nil, err
		}
		return &pb.GetSavedRoomResponse{Room: encodeSavedRoom(room)}, nil
	})
}
func (s *LibraryService) ListSavedRooms(ctx context.Context, _ *pb.ListSavedRoomsRequest) (*pb.ListSavedRoomsResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.ListSavedRoomsResponse, error) {
		rooms, err := s.store.ListSavedRooms(ctx, subject)
		if err != nil {
			return nil, err
		}
		response := &pb.ListSavedRoomsResponse{Rooms: make([]*pb.SavedRoom, 0, len(rooms))}
		for _, room := range rooms {
			response.Rooms = append(response.Rooms, encodeSavedRoom(room))
		}
		return response, nil
	})
}
func (s *LibraryService) DeleteSavedRoom(ctx context.Context, req *pb.DeleteSavedRoomRequest) (*pb.DeleteSavedRoomResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.DeleteSavedRoomResponse, error) {
		id, err := parseSavedID(req.GetId())
		if err != nil {
			return nil, err
		}
		expected, err := revision(req.GetExpectedRevision(), false)
		if err != nil {
			return nil, err
		}
		if err := s.store.DeleteSavedRoom(ctx, subject, id, expected); err != nil {
			return nil, err
		}
		return &pb.DeleteSavedRoomResponse{}, nil
	})
}
func (s *LibraryService) OpenSavedRoom(ctx context.Context, req *pb.OpenSavedRoomRequest) (*pb.OpenSavedRoomResponse, error) {
	return withLibrary(ctx, s, func(ctx context.Context, subject string) (*pb.OpenSavedRoomResponse, error) {
		id, err := parseSavedID(req.GetId())
		if err != nil {
			return nil, err
		}
		request := req.GetRequestId()
		if request == "" || len(request) > 64 || !utf8.ValidString(request) || strings.ContainsRune(request, 0) {
			return nil, storage.ErrInvalid
		}
		if room, err := s.rooms.lookupOpen(subject, id.String(), request); err != nil {
			return nil, err
		} else if room != nil {
			return &pb.OpenSavedRoomResponse{Room: room}, nil
		}
		definition, err := s.store.GetSavedRoom(ctx, subject, id)
		if err != nil {
			return nil, err
		}
		room, err := s.rooms.openDefinition(ctx, subject, id.String(), request, definition.Name, definition.CollaborativePlayback)
		if err != nil {
			return nil, err
		}
		return &pb.OpenSavedRoomResponse{Room: room}, nil
	})
}

// Open outcomes are retained independently of the active room for a bounded
// retry window, so a lost reply cannot create a second session on retry.
type openKey struct{ user, request string }
type openRecord struct {
	definition, roomID, inviteCode string
	inviteExpires                  int64
	expires                        time.Time
}

const maxOpenOutcomes = 1024
const openRetryWindow = 10 * time.Minute

func (s *Service) lookupOpenLocked(user, definition, request string) (*pb.CreateRoomResponse, error) {
	key := openKey{user, request}
	record, ok := s.opens[key]
	if !ok {
		return nil, nil
	}
	if !time.Now().Before(record.expires) {
		delete(s.opens, key)
		return nil, nil
	}
	if record.definition != definition {
		return nil, storage.ErrConflict
	}
	return &pb.CreateRoomResponse{RoomId: record.roomID, InviteCode: record.inviteCode, InviteExpiresUnixNanos: record.inviteExpires}, nil
}
func (s *Service) lookupOpen(user, definition, request string) (*pb.CreateRoomResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookupOpenLocked(user, definition, request)
}
func (s *Service) openDefinition(ctx context.Context, user, definition, request, name string, collaborative bool) (*pb.CreateRoomResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if response, err := s.lookupOpenLocked(user, definition, request); response != nil || err != nil {
		return response, err
	}
	now := time.Now()
	for key, record := range s.opens {
		if !now.Before(record.expires) {
			delete(s.opens, key)
		}
	}
	if len(s.opens) >= maxOpenOutcomes {
		return nil, status.Error(codes.ResourceExhausted, "room opening retry capacity reached")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	response, err := s.createRoomLocked(user, &pb.CreateRoomRequest{Name: name, CollaborativePlayback: collaborative})
	if err != nil {
		return nil, err
	}
	s.opens[openKey{user, request}] = openRecord{definition: definition, roomID: response.GetRoomId(), inviteCode: response.GetInviteCode(), inviteExpires: response.GetInviteExpiresUnixNanos(), expires: now.Add(openRetryWindow)}
	return response, nil
}
