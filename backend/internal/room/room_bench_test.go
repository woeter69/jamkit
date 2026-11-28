package room

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"testing"
	"time"

	"appljamkit/backend/internal/queue"
)

// These benchmarks measure command submission through the room actor, not
// gRPC transport or network delivery. Percentiles include client-side channel
// submission and waiting for the actor response. Fan-out also includes
// consuming the resulting event from every participant channel.
func BenchmarkRoomState(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, "benchmark", "host", Config{})
	if err != nil {
		b.Fatal(err)
	}
	if _, _, err := r.Join(ctx, "host"); err != nil {
		b.Fatal(err)
	}
	measureRoomOperation(b, func(_ int) error { _, err := r.State(ctx); return err })
	cancel()
	<-r.Done()
}

func BenchmarkRoomQueueFanout(b *testing.B) {
	for _, participants := range []int{1, 8, 32} {
		b.Run(strconv.Itoa(participants)+"_participants", func(b *testing.B) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r, err := New(ctx, "benchmark", "host", Config{MaxParticipants: participants, OutboundCapacity: 64})
			if err != nil {
				b.Fatal(err)
			}
			var version uint64
			channels := make([]<-chan Event, 0, participants)
			for i := 0; i < participants; i++ {
				id := "host"
				if i > 0 {
					id = fmt.Sprintf("guest-%d", i)
				}
				events, state, err := r.Join(ctx, id)
				if err != nil {
					b.Fatal(err)
				}
				version = state.Version
				channels = append(channels, events)
			}
			for _, events := range channels {
				for len(events) > 0 {
					<-events
				}
			}
			state, err := r.MutateQueue(ctx, "host", "seed", version, queue.Mutation{Action: queue.Add, Item: queue.Item{ID: "item", Provider: "demo", TrackID: "tone"}})
			if err != nil {
				b.Fatal(err)
			}
			version = state.Version
			for _, events := range channels {
				<-events
			}
			measureRoomOperation(b, func(i int) error {
				state, err := r.MutateQueue(ctx, "host", strconv.Itoa(i), version, queue.Mutation{Action: queue.Move, ItemID: "item", Position: 0})
				if err == nil {
					version = state.Version
					for _, events := range channels {
						e, ok := <-events
						if !ok || e.Kind != QueueChanged {
							return ErrClosed
						}
					}
				}
				return err
			})
			state, err = r.State(ctx)
			if err != nil {
				b.Fatal(err)
			}
			if len(state.Participants) != participants {
				b.Fatalf("slow participant evicted: got %d, want %d", len(state.Participants), participants)
			}
			cancel()
			<-r.Done()
		})
	}
}

func measureRoomOperation(b *testing.B, operate func(int) error) {
	b.Helper()
	durations := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		if err := operate(i); err != nil {
			b.Fatal(err)
		}
		durations[i] = time.Since(start).Nanoseconds()
	}
	b.StopTimer()
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	if len(durations) > 0 {
		b.ReportMetric(float64(durations[len(durations)/2]), "p50-ns/op")
		b.ReportMetric(float64(durations[(len(durations)*95+99)/100-1]), "p95-ns/op")
		b.ReportMetric(float64(durations[(len(durations)*99+99)/100-1]), "p99-ns/op")
	}
}
