// participant is a headless, separate-process TLS client for local sync demos.
// It dispatches a timer at the scheduled instant; it does not play audio.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"strings"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type options struct {
	addr, cert, tokenFile, user, create, invite, track     string
	waitParticipants                                       int
	reconnects                                             int
	stayConnected                                          bool
	autoAdvance                                            bool
	trackDuration                                          time.Duration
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
	flag.DurationVar(&o.clockOffset, "clock-offset", 0, "simulated client elapsed-clock offset")
	flag.DurationVar(&o.preparationDelay, "prepare-delay", 0, "simulated playback preparation time")
	flag.DurationVar(&o.syntheticDrift, "drift", 0, "synthetic playback position error to report")
	flag.DurationVar(&o.timeout, "timeout", 20*time.Second, "overall demo timeout")
	flag.IntVar(&o.reconnects, "reconnect-attempts", 8, "maximum transient stream reconnects (0-32)")
	flag.BoolVar(&o.stayConnected, "stay-connected", false, "follow later playback changes until room end or timeout")
	flag.DurationVar(&o.trackDuration, "track-duration", 0, "declared demo duration (zero is unknown; maximum 24h)")
	flag.BoolVar(&o.autoAdvance, "auto-advance", false, "advance demo queue after completion; requires duration and stay-connected")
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
	if o.cert == "" || o.tokenFile == "" || o.user == "" || (o.create == "") == (o.invite == "") || o.waitParticipants < 1 || o.waitParticipants > 32 || o.timeout <= 0 || o.preparationDelay < 0 || o.clockOffset < -24*time.Hour || o.clockOffset > 24*time.Hour || o.reconnects < 0 || o.reconnects > clientstate.MaxReconnects {
		return errors.New("require -ca, -token-file, -user, and exactly one of -create or -invite; check counts and durations")
	}
	if o.create == "" && o.track != "" {
		return errors.New("only the room creator may set -track")
	}
	if o.trackDuration < 0 || o.trackDuration > 24*time.Hour || (o.trackDuration > 0 && o.trackDuration < time.Millisecond) || ((o.trackDuration > 0 || o.autoAdvance) && o.track == "") || (o.autoAdvance && (o.trackDuration == 0 || !o.stayConnected)) {
		return errors.New("demo duration must be 1ms-24h or zero; automatic advance requires -track, -track-duration, and -stay-connected")
	}
	return nil
}

type received struct {
	event *pb.ServerEvent
	at    int64
	err   error
}

func run(ctx context.Context, o options, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	origin := time.Now()
	localNow := func() int64 { return int64(time.Since(origin) + o.clockOffset) }
	cert, err := os.ReadFile(o.cert)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cert) {
		return errors.New("invalid server certificate PEM")
	}
	token, err := readToken(o.tokenFile)
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(o.addr, grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(pool, "")), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<10), grpc.MaxCallSendMsgSize(64<<10)))
	if err != nil {
		return err
	}
	defer conn.Close()
	client := pb.NewJamServiceClient(conn)
	initialCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	emit := func(kind string, fields map[string]any) error {
		fields["event"] = kind
		fields["user"] = o.user
		return json.NewEncoder(out).Encode(fields)
	}
	var roomID string
	if o.create != "" {
		res, err := client.CreateRoom(initialCtx, &pb.CreateRoomRequest{Name: o.create})
		if err != nil {
			return err
		}
		roomID = res.GetRoomId()
		if err := emit("room", map[string]any{"room_id": roomID, "invite_code": res.GetInviteCode()}); err != nil {
			return err
		}
	} else {
		res, err := client.JoinRoom(initialCtx, &pb.JoinRoomRequest{InviteCode: o.invite})
		if err != nil {
			return err
		}
		roomID = res.GetRoomId()
		if err := emit("joined", map[string]any{"room_id": roomID}); err != nil {
			return err
		}
	}
	progress := &bootstrapProgress{durationMillis: o.trackDuration.Milliseconds()}
	for attempt := 0; ; attempt++ {
		currentToken, err := readToken(o.tokenFile)
		if err != nil {
			return err
		}
		attemptCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+currentToken)
		err = runAttempt(attemptCtx, o, client, roomID, localNow, progress, emit)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// An expiry is retried only if credentials were actually replaced. The
		// client never manufactures or refreshes account credentials itself.
		changedToken := false
		if status.Code(err) == codes.Unauthenticated {
			replacement, readErr := readToken(o.tokenFile)
			if readErr != nil {
				return readErr
			}
			changedToken = replacement != currentToken
		}
		if attempt >= o.reconnects || (!clientstate.Retryable(err) && !changedToken) {
			return err
		}
		delay := clientstate.RetryDelay(attempt + 1)
		if emitErr := emit("reconnecting", map[string]any{"attempt": attempt + 1, "delay_millis": delay.Milliseconds(), "reason": status.Code(err).String()}); emitErr != nil {
			return emitErr
		}
		if err := clientstate.Wait(ctx, delay); err != nil {
			return err
		}
	}
}

func readToken(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || len(raw) > 4096 {
		return "", errors.New("access token file must contain 1-4096 bytes")
	}
	return token, nil
}
