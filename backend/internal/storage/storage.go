package storage

import (
	"context"
	"errors"

	"appljamkit/backend/internal/storage/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store holds durable PostgreSQL access only. Active room state never enters it.
type Store struct {
	pool    *pgxpool.Pool
	Queries *db.Queries
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if databaseURL == "" {
		return nil, errors.New("database URL required")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool, Queries: db.New(pool)}, nil
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}
