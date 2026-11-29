package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/clientstate"
	"appljamkit/backend/internal/clock"
)

func runAttempt(parent context.Context, o options, client pb.JamServiceClient, roomID string, localNow func() int64, progress *bootstrapProgress, emit func(string, map[string]any) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stream, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	pump := newPump(ctx, cancel, stream, localNow)
	hello := &pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: roomID, ParticipantId: o.user, UseElapsedTime: true, KnownClockId: progress.clockID, KnownRoomSessionId: progress.sessionID, LastSeenSequence: progress.sequence}}}
	if err := pump.send(hello); err != nil {
		return err
	}
	incoming := pump.incoming
	started := time.Now()
	lastServer := started
	var recovered bool
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var trigger <-chan time.Time
	var preparation <-chan time.Time
	var preparationGeneration, latestGeneration, scheduledGeneration uint64
	var basePosition time.Duration
	var preparedGeneration uint64
	var readinessPending bool
	var pendingSchedule *pb.PlaybackSchedule
	var currentSchedule *pb.PlaybackSchedule
	var triggerTimer, preparationTimer *time.Timer
	defer func() {
		if triggerTimer != nil {
			triggerTimer.Stop()
		}
		if preparationTimer != nil {
			preparationTimer.Stop()
		}
	}()
	cancelPending := func() {
		currentSchedule = nil
		pendingSchedule = nil
		trigger = nil
		preparation = nil
		readinessPending = false
		if triggerTimer != nil {
			triggerTimer.Stop()
		}
		if preparationTimer != nil {
			preparationTimer.Stop()
		}
	}
	var window clock.Window
	binding := clientstate.Binding{RoomID: roomID}
	var lastProbe int64
	var successfulProbes int
	send := func(event *pb.ClientEvent) error {
		if err := binding.Stamp(event); err != nil {
			return err
		}
		return pump.send(event)
	}
	var estimate clock.Estimate
	var scheduled, scheduledElapsed int64
	var playbackVersion, playingGeneration uint64
	var triggered bool
	var snapshotSeen bool
	var host string
	var collaborative bool
	participants := map[string]bool{}
	sendProbe := func() error {
		now := localNow()
		probe, err := window.Begin(now)
		if err != nil {
			return err
		}
		lastProbe = now
		return send(&pb.ClientEvent{Payload: &pb.ClientEvent_ClockProbe{ClockProbe: &pb.ClockProbe{ProbeId: probe.ID, ClientSendElapsedNanos: probe.Sent}}})
	}
	sendDrift := func() error {
		current, err := window.Estimate(localNow())
		if err != nil {
			return err
		}
		observed, err := current.ServerTime(localNow())
		if err != nil {
			return err
		}
		position := basePosition + time.Duration(observed-scheduledElapsed) + o.syntheticDrift
		if position < 0 {
			position = 0
		}
		return send(&pb.ClientEvent{Payload: &pb.ClientEvent_Drift{Drift: &pb.DriftReport{PlaybackStateVersion: playbackVersion, ReportedPositionMillis: position.Milliseconds(), ObservedServerElapsedNanos: observed, CanSeek: true, ClockUncertaintyNanos: int64(current.Uncertainty)}}})
	}
	armSchedule := func(schedule *pb.PlaybackSchedule) error {
		if pump.dead() {
			return nil
		}
		generation := schedule.GetGeneration()
		if generation < latestGeneration || generation == scheduledGeneration {
			return nil
		}
		if generation > latestGeneration {
			cancelPending()
		}
		latestGeneration = generation
		currentSchedule = schedule
		if preparedGeneration != generation || window.FreshCount(localNow()) < 5 || binding.Recovering {
			if preparedGeneration != generation && preparationGeneration != generation {
				preparationGeneration = generation
				preparationTimer = time.NewTimer(o.preparationDelay)
				preparation = preparationTimer.C
			}
			pendingSchedule = schedule
			return nil
		}
		current, err := window.Estimate(localNow())
		if err != nil || current.Uncertainty > 50*time.Millisecond {
			pendingSchedule = schedule
			return nil
		}
		estimate = current
		pendingSchedule = nil
		scheduledGeneration = generation
		if triggerTimer != nil {
			triggerTimer.Stop()
		}
		state := schedule.GetState()
		basePosition = time.Duration(state.GetPositionMillis()) * time.Millisecond
		scheduled = state.GetScheduledStartUnixNanos()
		scheduledElapsed = state.GetScheduledStartElapsedNanos()
		if state.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING {
			playbackVersion = state.GetStateVersion()
			playingGeneration = generation
		} else if playingGeneration != generation {
			playbackVersion = 0
		}
		now := localNow()
		serverNow, err := estimate.ServerTime(now)
		if err != nil {
			return err
		}
		wait := time.Duration(scheduledElapsed - serverNow)
		localDeadline := time.Now().Add(o.clockOffset).Add(wait)
		if err := emit("scheduled", map[string]any{"server_start_unix_nanos": scheduled, "server_start_elapsed_nanos": scheduledElapsed, "local_deadline_unix_nanos": localDeadline.UnixNano(), "clock_id": binding.ClockID, "room_session_id": binding.SessionID}); err != nil {
			return err
		}
		triggerTimer = time.NewTimer(wait)
		trigger = triggerTimer.C
		return nil
	}

	advanceBootstrap := func() error {
		if pump.dead() || o.track == "" || !snapshotSeen || binding.Recovering || progress.suppressed || window.FreshCount(localNow()) < 5 || len(participants) < o.waitParticipants {
			return nil
		}
		if host != o.user && !collaborative {
			progress.suppressed = true
			return emit("control_unavailable", map[string]any{"reason": "playback authority changed"})
		}
		if !progress.queueSent {
			event := &pb.ClientEvent{RequestId: "queue-demo", ExpectedStateVersion: binding.Version, Payload: &pb.ClientEvent_Queue{Queue: &pb.QueueMutation{Action: pb.QueueMutation_ACTION_ADD, Item: &pb.QueueItem{Id: "demo-track", Provider: "demo", TrackId: o.track, DurationMillis: o.trackDuration.Milliseconds()}}}}
			if err := send(event); err != nil {
				return err
			}
			progress.queueSent = true
		} else if progress.queueDone && !progress.playSent {
			play := &pb.PlayRequest{TrackId: o.track}
			if o.trackDuration > 0 {
				play = &pb.PlayRequest{QueueItemId: "demo-track", AutoAdvance: o.autoAdvance}
			}
			event := &pb.ClientEvent{RequestId: "play-demo", ExpectedStateVersion: binding.Version, Payload: &pb.ClientEvent_Play{Play: play}}
			if err := send(event); err != nil {
				return err
			}
			progress.playSent = true
		}
		return nil
	}

	flushReadiness := func() error {
		if !readinessPending || binding.Recovering || pump.dead() {
			return nil
		}
		if err := send(&pb.ClientEvent{RequestId: fmt.Sprintf("ready-%d", preparedGeneration), Payload: &pb.ClientEvent_Readiness{Readiness: &pb.Readiness{Generation: preparedGeneration, Ready: true, PreparationMillis: o.preparationDelay.Milliseconds()}}}); err != nil {
			return err
		}
		readinessPending = false
		return nil
	}

	var guard clock.Guard
	var clockGeneration uint64
	observeClock := func() error {
		if !guard.Observe(time.Now(), localNow()) || binding.ClockID == "" {
			return nil
		}
		clockGeneration++
		window.Reset(binding.ClockID)
		successfulProbes = 0
		lastProbe = localNow() - int64(time.Second)
		if triggerTimer != nil {
			triggerTimer.Stop()
		}
		trigger = nil
		scheduledGeneration = 0
		if !triggered && currentSchedule != nil {
			pendingSchedule = currentSchedule
			preparedGeneration = 0
			preparationGeneration = latestGeneration
			if preparationTimer != nil {
				preparationTimer.Stop()
			}
			preparationTimer = time.NewTimer(o.preparationDelay)
			preparation = preparationTimer.C
		}
		return emit("unsynchronized", map[string]any{"reason": "clock discontinuity; resampling required"})
	}
	for {
		select {
		case <-ctx.Done():
			select {
			case err := <-pump.errors:
				return err
			default:
				return ctx.Err()
			}
		case err := <-pump.errors:
			return err
		case <-ticker.C:
			if pump.dead() {
				cancelPending()
				continue
			}
			if err := observeClock(); err != nil {
				return err
			}
			if binding.ClockID != "" && !binding.Recovering && localNow()-lastProbe >= int64(time.Second) {
				if err := sendProbe(); err != nil && !errors.Is(err, clock.ErrProbe) {
					return err
				}
			}
			if !recovered && time.Since(started) > 5*time.Second {
				return clientstate.ErrHandshake
			}
			if recovered && time.Since(lastServer) > 5*time.Second {
				return clientstate.ErrSilence
			}
			if err := advanceBootstrap(); err != nil {
				return err
			}
		case <-preparation:
			if pump.dead() {
				cancelPending()
				continue
			}
			before := clockGeneration
			if err := observeClock(); err != nil {
				return err
			}
			if before != clockGeneration {
				continue
			}
			preparation = nil
			if preparationGeneration != latestGeneration {
				continue
			}
			preparedGeneration = preparationGeneration
			if pendingSchedule != nil {
				if err := armSchedule(pendingSchedule); err != nil {
					return err
				}
			} else {
				readinessPending = true
				if err := flushReadiness(); err != nil {
					return err
				}
			}
		case <-trigger:
			if pump.dead() {
				cancelPending()
				continue
			}
			if err := observeClock(); err != nil {
				return err
			}
			if trigger == nil {
				continue
			}
			current, err := window.Estimate(localNow())
			if err != nil || window.FreshCount(localNow()) < 5 || current.Uncertainty > 50*time.Millisecond {
				trigger = nil
				scheduledGeneration = 0
				pendingSchedule = currentSchedule
				if err := emit("unsynchronized", map[string]any{"reason": "clock estimate is stale or too uncertain"}); err != nil {
					return err
				}
				continue
			}
			serverNow, err := current.ServerTime(localNow())
			if err != nil {
				return err
			}
			position := basePosition + time.Duration(serverNow-scheduledElapsed)
			if position < 0 {
				position = 0
			}
			if err := emit("trigger", map[string]any{"server_start_unix_nanos": scheduled, "local_trigger_unix_nanos": time.Now().Add(o.clockOffset).UnixNano(), "position_millis": position.Milliseconds()}); err != nil {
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
			if !o.stayConnected {
				return nil
			}
			triggered = true
			trigger = nil
		case msg := <-incoming:
			if err := observeClock(); err != nil {
				return err
			}
			if msg.err != nil {
				return msg.err
			}
			lastServer = time.Now()
			e := msg.event
			applied, err := binding.Apply(e)
			if err != nil {
				cancelPending()
				return err
			}
			if !applied {
				continue
			}
			progress.clockID = binding.ClockID
			progress.sessionID = binding.SessionID
			progress.sequence = binding.Sequence
			switch {
			case e.GetSnapshot() != nil:
				snapshot := e.GetSnapshot()
				if err := progress.recover(o.user, o.track, snapshot); err != nil {
					return err
				}
				host = snapshot.GetHostId()
				collaborative = snapshot.GetCollaborativePlayback()
				for _, id := range snapshot.GetParticipantIds() {
					participants[id] = true
				}
				cancelPending()
				window.Reset(binding.ClockID)
				successfulProbes = 0
				latestGeneration = e.GetSnapshot().GetPlayback().GetGeneration()
				snapshotPlayback := e.GetSnapshot().GetPlayback()
				if snapshotPlayback.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PREPARING || snapshotPlayback.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_SCHEDULED || snapshotPlayback.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING {
					if snapshotPlayback.GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_PREPARING {
						pendingSchedule = &pb.PlaybackSchedule{Generation: latestGeneration, State: snapshotPlayback}
					}
					preparationGeneration = latestGeneration
					preparationTimer = time.NewTimer(o.preparationDelay)
					preparation = preparationTimer.C
				}
				snapshotSeen = true
				if err := emit("snapshot", map[string]any{"participants": len(e.GetSnapshot().GetParticipantIds()), "state_version": e.GetStateVersion(), "playback_status": snapshotPlayback.GetStatus().String(), "track_id": snapshotPlayback.GetTrackId(), "queue_item_id": snapshotPlayback.GetQueueItemId(), "duration_millis": snapshotPlayback.GetDurationMillis(), "position_millis": snapshotPlayback.GetPositionMillis(), "completion_reason": snapshotPlayback.GetCompletionReason()}); err != nil {
					return err
				}
			case e.GetRecoveryComplete() != nil:
				recovered = true
				if err := flushReadiness(); err != nil {
					return err
				}
				if err := emit("recovered", map[string]any{"sequence": binding.Sequence, "clock_id": binding.ClockID, "room_session_id": binding.SessionID}); err != nil {
					return err
				}
				if !pump.dead() {
					if err := sendProbe(); err != nil {
						return err
					}
				}
			case e.GetClockReply() != nil:
				reply := e.GetClockReply()
				exchange := clock.Exchange{T1: reply.GetClientSendElapsedNanos(), T2: reply.GetServerReceiveElapsedNanos(), T3: reply.GetServerSendElapsedNanos(), T4: msg.at}
				if err := window.Accept(e.GetClockId(), reply.GetProbeId(), exchange); err != nil {
					if errors.Is(err, clock.ErrProbe) {
						continue
					}
					return err
				}
				successfulProbes = window.FreshCount(localNow())
				estimate, err = window.Estimate(localNow())
				if err != nil {
					return err
				}
				if successfulProbes < 5 && !pump.dead() {
					if err := sendProbe(); err != nil {
						return err
					}
				} else {
					if err := emit("clock", map[string]any{"offset_nanos": int64(estimate.Offset), "rtt_nanos": int64(estimate.RTT), "uncertainty_nanos": int64(estimate.Uncertainty), "clock_id": binding.ClockID}); err != nil {
						return err
					}
					if pendingSchedule != nil {
						if err := armSchedule(pendingSchedule); err != nil {
							return err
						}
					}
				}
			case e.GetQueue() != nil:
				if o.track != "" {
					if err := progress.observeQueue(o.user, o.track, e.GetQueue()); err != nil {
						return err
					}
				}
			case e.GetPresence() != nil:
				presence := e.GetPresence()
				if presence.GetJoined() {
					participants[presence.GetParticipantId()] = true
				} else {
					delete(participants, presence.GetParticipantId())
				}
			case e.GetHostTransfer() != nil:
				host = e.GetHostTransfer().GetNewHostId()
			case e.GetPermissionChange() != nil:
				collaborative = e.GetPermissionChange().GetCollaborativePlayback()
			case e.GetPrepare() != nil:
				p := e.GetPrepare()
				if err := emit("prepare", map[string]any{"track_id": p.GetTrackId()}); err != nil {
					return err
				}
				if p.GetGeneration() < latestGeneration || (p.GetGeneration() == preparationGeneration && preparationGeneration != 0) {
					continue
				}
				cancelPending()
				triggered = false
				if o.track != "" {
					progress.suppressed = true
				}
				latestGeneration = p.GetGeneration()
				preparationGeneration = latestGeneration
				preparationTimer = time.NewTimer(o.preparationDelay)
				preparation = preparationTimer.C

			case e.GetSchedule() != nil:
				if err := armSchedule(e.GetSchedule()); err != nil {
					return err
				}
			case e.GetPlaybackState() != nil:
				state := e.GetPlaybackState()
				if state.GetGeneration() < latestGeneration {
					continue
				}
				latestGeneration = state.GetGeneration()
				if state.GetStatus() != pb.PlaybackStatus_PLAYBACK_STATUS_PLAYING {
					if state.GetStatus() == pb.PlaybackStatus_PLAYBACK_STATUS_ENDED {
						if err := emit("ended", map[string]any{"track_id": state.GetTrackId(), "queue_item_id": state.GetQueueItemId(), "position_millis": state.GetPositionMillis(), "reason": state.GetCompletionReason()}); err != nil {
							return err
						}
					}
					cancelPending()
					triggered = false
					continue
				}
				playbackVersion = state.GetStateVersion()
				playingGeneration = state.GetGeneration()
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
				if !o.stayConnected {
					return nil
				}
			case e.GetRoomEnded() != nil:
				cancelPending()
				return nil
			case e.GetError() != nil:
				if e.GetError().GetCode() == "STALE_STATE" && strings.HasPrefix(e.GetError().GetRequestId(), "ready-") {
					continue
				}
				rejection := e.GetError()
				if rejection.GetCode() == "STALE_STATE" {
					if rejection.GetRequestId() == "queue-demo" {
						progress.queueSent = false
					}
					if rejection.GetRequestId() == "play-demo" {
						progress.playSent = false
					}
					return clientstate.ErrRecovery
				}
				if rejection.GetCode() == "DUPLICATE_REQUEST" {
					return clientstate.ErrRecovery
				}
				return fmt.Errorf("room command rejected: %s: %s", rejection.GetCode(), rejection.GetMessage())
			}
			if err := advanceBootstrap(); err != nil {
				return err
			}
		}
	}
}
