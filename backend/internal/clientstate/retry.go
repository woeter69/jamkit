package clientstate

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	ErrSilence          = errors.New("server response deadline exceeded")
	ErrHandshake        = errors.New("snapshot recovery deadline exceeded")
	ErrOutbound         = errors.New("client outgoing queue full")
	ErrSendTimeout      = errors.New("client stream send deadline exceeded")
	ErrCommandUncertain = errors.New("pending command outcome is uncertain; inspect the room before issuing a new command")
)

const MaxReconnects = 32

func Retryable(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, ErrSilence) || errors.Is(err, ErrHandshake) || errors.Is(err, ErrOutbound) || errors.Is(err, ErrSendTimeout) || errors.Is(err, ErrGap) || errors.Is(err, ErrEpoch) || errors.Is(err, ErrRecovery) {
		return true
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}

// RetryDelay uses 50-100% jitter around a capped exponential delay. The attempt
// count is not reset by a short-lived recovery, so flapping remains bounded.
func RetryDelay(attempt int) time.Duration { return retryDelay(attempt, rand.Float64()) }
func retryDelay(attempt int, fraction float64) time.Duration {
	delay := 100 * time.Millisecond
	for i := 1; i < attempt && delay < 2*time.Second; i++ {
		delay *= 2
	}
	if delay > 2*time.Second {
		delay = 2 * time.Second
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	return delay/2 + time.Duration(float64(delay/2)*fraction)
}
func Wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
