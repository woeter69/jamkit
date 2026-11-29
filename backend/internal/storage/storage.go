package storage

import (
	"context"
	"errors"

	"appljamkit/backend/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store holds durable PostgreSQL access only. Active room state never enters it.
type Store struct {
	pool *pgxpool.Pool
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
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) CheckSchema(ctx context.Context) error { return migrations.Check(ctx, s.pool) }
func (s *Store) Ping(ctx context.Context) error        { return s.pool.Ping(ctx) }
