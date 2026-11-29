// migrate applies explicit SQL migrations to the DATABASE_URL database.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"appljamkit/backend/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := run(ctx, os.Getenv("DATABASE_URL")); err != nil {
		// Connection errors can contain a DSN or password. Keep this CLI output
		// generic; do not print connection configuration or credentials.
		fmt.Fprintln(os.Stderr, "database migration failed:", err)
		os.Exit(1)
	}
	fmt.Printf("Database schema is at version %d\n", migrations.Version)
}
func run(ctx context.Context, databaseURL string) error {
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("invalid DATABASE_URL")
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("database connection failed")
	}
	return migrations.Apply(ctx, pool)
}
