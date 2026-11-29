package clientstate

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRetryPolicyDistinguishesTransportAndAuthorityFailures(t *testing.T) {
	for _, err := range []error{io.EOF, ErrGap, ErrSilence, status.Error(codes.Unavailable, "network"), status.Error(codes.ResourceExhausted, "busy")} {
		if !Retryable(err) {
			t.Fatalf("transient not retryable: %v", err)
		}
	}
	for _, err := range []error{ErrCommandUncertain, context.Canceled, status.Error(codes.Aborted, "replaced"), status.Error(codes.PermissionDenied, "removed"), status.Error(codes.Unauthenticated, "expired"), status.Error(codes.NotFound, "room ended")} {
		if Retryable(err) {
			t.Fatalf("terminal retried: %v", err)
		}
	}
	for i := 1; i <= 32; i++ {
		low, high := retryDelay(i, 0), retryDelay(i, 1)
		if low < 50*time.Millisecond || high > 2*time.Second || high != 2*low {
			t.Fatalf("delay bounds %d: %s %s", i, low, high)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Wait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
