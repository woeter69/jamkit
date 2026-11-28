// participant is a headless, separate-process TLS client for local sync demos.
// It dispatches a timer at the scheduled instant; it does not play audio.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clock"
	"appljamkit/backend/internal/playback"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

type options struct {
	addr, cert, tokenFile, user, create, invite, track     string
	waitParticipants                                       int
	clockOffset, preparationDelay, syntheticDrift, timeout time.Duration
}

func main() {
	var o options
	flag.StringVar(&o.addr, "addr", "127.0.0.1:7443", "TLS gRPC server address")
	flag.StringVar(&o.cert, "ca", "", "server certificate PEM")
	flag.StringVar(&o.tokenFile, "token-file", "", "private file containing a development access token")
	flag.StringVar(&o.user, "user", "", "user ID matching the access token subject")
	flag.StringVar(&o.create, "create", "", "create a room with this name")
	flag.StringVar(&o.invite, "invite", "", "join this room invite code")
	flag.StringVar(&o.track, "track", "", "demo track ID to queue and schedule as host")
	flag.IntVar(&o.waitParticipants, "wait-participants", 1, "host waits for this many connected participants")
	flag.DurationVar(&o.clockOffset, "clock-offset", 0, "simulated client wall-clock offset")
	flag.DurationVar(&o.preparationDelay, "prepare-delay", 0, "simulated playback preparation time")
	flag.DurationVar(&o.syntheticDrift, "drift", 0, "synthetic playback position error to report")
	flag.DurationVar(&o.timeout, "timeout", 20*time.Second, "overall demo timeout")
	flag.Parse()
	if err := validate(o); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	if err := run(ctx, o, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func validate(o options) error {
	if o.cert == "" || o.tokenFile == "" || o.user == "" || (o.create == "") == (o.invite == "") || o.waitParticipants < 1 || o.waitParticipants > 64 || o.timeout <= 0 || o.preparationDelay < 0 {
		return errors.New("require -ca, -token-file, -user, and exactly one of -create or -invite; check counts and durations")
	}
	if o.create == "" && o.track != "" {
		return errors.New("only the room creator may set -track")
	}
	return nil
}

type received struct {
	event *pb.ServerEvent
	at    time.Time
	err   error
}

func run(ctx context.Context, o options, out io.Writer) error {
	cert, err := os.ReadFile(o.cert)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cert) {
		return errors.New("invalid server certificate PEM")
	}
	token, err := os.ReadFile(o.tokenFile)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(token)) == "" {
		return errors.New("empty access token")
	}
	conn, err := grpc.NewClient(o.addr, grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(pool, "")), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<10), grpc.MaxCallSendMsgSize(64<<10)))
	if err != nil {
		return err
	}
	defer conn.Close()
	client := pb.NewJamServiceClient(conn)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+strings.TrimSpace(string(token)))
	emit := func(kind string, fields map[string]any) error {
		fields["event"] = kind
		fields["user"] = o.user
		return json.NewEncoder(out).Encode(fields)
	}
	var roomID string
	if o.create != "" {
		res, err := client.CreateRoom(ctx, &pb.CreateRoomRequest{Name: o.create})
		if err != nil {
			return err
		}
		roomID = res.GetRoomId()
		if err := emit("room", map[string]any{"room_id": roomID, "invite_code": res.GetInviteCode()}); err != nil {
			return err
		}
	} else {
		res, err := client.JoinRoom(ctx, &pb.JoinRoomRequest{InviteCode: o.invite})
		if err != nil {
			return err
		}
		roomID = res.GetRoomId()
		if err := emit("joined", map[string]any{"room_id": roomID}); err != nil {
			return err
		}
	}
	stream, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: roomID, ParticipantId: o.user}}}); err != nil {
		return err
	}
	incoming := make(chan received, 1)
	go func() {
		for {
			e, err := stream.Recv()
			select {
			case incoming <- received{e, time.Now().Add(o.clockOffset), err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var trigger <-chan time.Time
	var samples []clock.Sample
	var sentT1 time.Time
	var estimate clock.Estimate
	var scheduled int64
	var playbackVersion uint64
	var triggered bool
	var queueSent, playSent, snapshotSeen bool
	sendProbe := func() error {
		sentT1 = time.Now().Add(o.clockOffset)
		return stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ClientSendUnixNanos: sentT1.UnixNano()}}})
	}
	sendDrift := func() error {
		observed := time.Now().Add(estimate.Offset)
		position := observed.Sub(time.Unix(0, scheduled)) + o.syntheticDrift
		return stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Drift{Drift: &pb.DriftReport{PlaybackStateVersion: playbackVersion, ReportedPositionMillis: position.Milliseconds(), ObservedServerUnixNanos: observed.UnixNano(), CanSeek: true, ClockUncertaintyNanos: int64(estimate.Uncertainty)}}})
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if o.track == "" || !snapshotSeen || queueSent || len(samples) < 5 {
				continue
			}
			state, err := client.GetRoomState(ctx, &pb.GetRoomStateRequest{RoomId: roomID})
			if err != nil {
				return err
			}
			if len(state.GetParticipantIds()) < o.waitParticipants {
				continue
			}
			queueSent = true
			err = stream.Send(&pb.ClientEvent{RequestId: "queue-" + o.user, ExpectedStateVersion: state.GetStateVersion(), Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "demo-" + o.user, Provider: "demo", TrackId: o.track}}}})
			if err != nil {
				return err
			}
		case <-trigger:
			if err := emit("trigger", map[string]any{"server_start_unix_nanos": scheduled, "local_trigger_unix_nanos": time.Now().Add(o.clockOffset).UnixNano()}); err != nil {
				return err
			}
			if o.syntheticDrift != 0 {
				triggered = true
				trigger = nil
				if playbackVersion != 0 {
					if err := sendDrift(); err != nil {
						return err
					}
				}
				continue
			}
			return nil
		case msg := <-incoming:
			if msg.err != nil {
				return msg.err
			}
			e := msg.event
			switch {
			case e.GetSnapshot() != nil:
				snapshotSeen = true
				if err := emit("snapshot", map[string]any{"participants": len(e.GetSnapshot().GetParticipantIds()), "state_version": e.GetStateVersion()}); err != nil {
					return err
				}
				if err := sendProbe(); err != nil {
					return err
				}
			case e.GetClockReply() != nil:
				reply := e.GetClockReply()
				if reply.GetClientSendUnixNanos() != sentT1.UnixNano() {
					return errors.New("unexpected clock reply")
				}
				samples = append(samples, clock.Sample{T1: sentT1, T2: time.Unix(0, reply.GetServerReceiveUnixNanos()), T3: time.Unix(0, reply.GetServerSendUnixNanos()), T4: msg.at})
				if len(samples) < 5 {
					if err := sendProbe(); err != nil {
						return err
					}
				} else {
					estimate, err = clock.EstimateSamples(samples)
					if err != nil {
						return err
					}
					if err := emit("clock", map[string]any{"offset_nanos": int64(estimate.Offset), "rtt_nanos": int64(estimate.RTT), "uncertainty_nanos": int64(estimate.Uncertainty)}); err != nil {
						return err
					}
				}
			case e.GetQueue() != nil && o.track != "" && queueSent && !playSent:
				playSent = true
				if err := stream.Send(&pb.ClientEvent{RequestId: "play-" + o.user, ExpectedStateVersion: e.GetStateVersion(), Payload: &pb.ClientEvent_Play{Play: &pb.PlayRequest{TrackId: o.track}}}); err != nil {
					return err
				}
			case e.GetPrepare() != nil:
				p := e.GetPrepare()
				if err := emit("prepare", map[string]any{"track_id": p.GetTrackId()}); err != nil {
					return err
				}
				if o.preparationDelay > 0 {
					select {
					case <-time.After(o.preparationDelay):
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: p.GetGeneration(), Ready: true, PreparationMillis: o.preparationDelay.Milliseconds()}}}); err != nil {
					return err
				}
			case e.GetSchedule() != nil:
				if len(samples) < 5 {
					return errors.New("schedule arrived before clock estimation")
				}
				state := e.GetSchedule().GetState()
				scheduled, playbackVersion = state.GetScheduledStartUnixNanos(), 0
				localNow := time.Now().Add(o.clockOffset)
				localDeadline := playback.Deadline(localNow, time.Unix(0, scheduled), estimate.Offset)
				realDeadline := localDeadline.Add(-o.clockOffset)
				if err := emit("scheduled", map[string]any{"server_start_unix_nanos": scheduled, "local_deadline_unix_nanos": localDeadline.UnixNano()}); err != nil {
					return err
				}
				trigger = time.After(time.Until(realDeadline))
			case e.GetPlaybackState() != nil && e.GetPlaybackState().GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING:
				playbackVersion = e.GetPlaybackState().GetStateVersion()
				if triggered {
					if err := sendDrift(); err != nil {
						return err
					}
				}
			case e.GetDriftAssessment() != nil:
				a := e.GetDriftAssessment()
				if err := emit("drift", map[string]any{"drift_millis": a.GetDriftMillis(), "action": a.GetAction().String()}); err != nil {
					return err
				}
				return nil
			case e.GetError() != nil:
				return fmt.Errorf("room command rejected: %s: %s", e.GetError().GetCode(), e.GetError().GetMessage())
			}
		}
	}
}
