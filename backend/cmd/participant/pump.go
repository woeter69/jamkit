package main

import (
	"context"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
	"google.golang.org/grpc"
)

// streamPump has one writer and one receiver per attempt. A blocked Send has
// its own deadline and cannot prevent the event loop from noticing disconnects.
type streamPump struct {
	incoming <-chan received
	errors   <-chan error
	outgoing chan<- *pb.ClientEvent
	ctx      context.Context
	readDone <-chan struct{}
}

func newPump(ctx context.Context, cancel context.CancelFunc, stream grpc.BidiStreamingClient[pb.ClientEvent, pb.ServerEvent], now func() int64) *streamPump {
	incoming := make(chan received, 16)
	failures := make(chan error, 1)
	outgoing := make(chan *pb.ClientEvent, 16)
	readDone := make(chan struct{})
	fail := func(err error) {
		select {
		case failures <- err:
		default:
		}
		cancel()
	}
	go func() {
		defer close(readDone)
		for {
			event, err := stream.Recv()
			at := now()
			select {
			case incoming <- received{event, at, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case event := <-outgoing:
				if ctx.Err() != nil {
					return
				}
				done := make(chan struct{})
				timer := time.AfterFunc(2*time.Second, func() {
					select {
					case <-done:
						return
					default:
						fail(clientstate.ErrSendTimeout)
					}
				})
				err := stream.Send(event)
				close(done)
				timer.Stop()
				if err != nil {
					// Recv carries the authoritative gRPC status. In particular,
					// Send's io.EOF must not hide removal or takeover behind a retry.
					wait := time.NewTimer(2 * time.Second)
					select {
					case <-readDone:
					case <-ctx.Done():
					case <-wait.C:
						fail(err)
					}
					wait.Stop()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return &streamPump{incoming: incoming, errors: failures, outgoing: outgoing, ctx: ctx, readDone: readDone}
}
func (p *streamPump) send(event *pb.ClientEvent) error {
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	default:
	}
	select {
	case p.outgoing <- event:
		return nil
	case <-p.ctx.Done():
		return p.ctx.Err()
	default:
		return clientstate.ErrOutbound
	}
}

func (p *streamPump) dead() bool {
	select {
	case <-p.readDone:
		return true
	default:
		return false
	}
}
