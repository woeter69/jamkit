# Network protocol definition

## Service

`JamService` exposes unary `GetIdentity`, `CreateRoom`, `JoinRoom`, and `GetRoomState`, plus bidirectional streaming `Connect`. Shared versioned Protocol Buffers define the service and event envelopes. Buf will lint, check breaking changes, and generate Go, Swift, and Kotlin code with native plugins.

The first Go implementation includes a demo gRPC server, a standalone JWT-verified TLS server, and generated Go stubs. Demo identity comes from `x-demo-user` metadata plus one shared bearer token; the runnable demo uses an ephemeral certificate and TLS on loopback, but that shared token does not prevent impersonation. The standalone server derives identity from a verified Ed25519 JWT subject and ignores `x-demo-user`. Integration tests cover invitation checks, queue addition, preparation, readiness, a common scheduled timestamp, the `Playing` transition, a targeted drift assessment, a clean reconnect, TLS authentication, and graceful shutdown. A reconnect receives a full room snapshot containing queue and playback state. Connection takeover now replaces the previous stream and fences its commands and deferred cleanup. Pause, seek, resume, host transfer, permission changes, participant removal, room end, and heartbeat replies are implemented. Private clock/error replies have sequence zero; room broadcasts remain contiguous. Elapsed-mode streams now receive a full snapshot followed by an explicit recovery completion marker. The headless participant now retries transient stream failures with bounded backoff and full snapshot reconciliation. Retained event replay, native recovery, and external account sign-in remain unimplemented.

## Durable personal data

The standalone server also registers `LibraryService` for verified-JWT accounts, revisioned preferences, and owned saved-room definitions. It uses unary RPCs; active room streams remain independent. See [personal library RPCs](library.md) for fields, ownership, retry semantics, quotas, and database prerequisites.

## Envelope fields

Current protobufs carry elapsed scheduling/probe fields, a server clock ID, a room-session ID, and an explicit recovery completion marker. Go network clients set `ConnectHello.use_elapsed_time` and stamp subsequent events with the received identities. Wrong identities terminate the stream before dispatch. The old Unix clock/playback fields retain their numbers as deprecated compatibility projections; UTC event timestamps remain metadata. Playback generation is independent of room state version.

Client events carry request ID, room session ID, expected state version where mutation requires it, and oneof payload. Identity comes from the authenticated stream binding, not a trusted identity field in the payload. Server envelopes distinguish shared room events from private session messages. Both carry room session ID, clock ID, and server elapsed timestamp as applicable. Message types cover hello/reconnect, snapshot and recovery completion, presence, queue mutation and snapshot, prepare, readiness, scheduled play, playback state, clock probe/reply, drift report, host transfer, permissions, leave/end, heartbeat, and structured error.

Shared room events alone receive a contiguous `sequence`, starting at one per active room session. The current implementation retains no replay history and always uses a full snapshot. Each applied shared state mutation increments `state_version`; one mutation may publish several events with the same resulting version. Private replies, errors, heartbeats, clock samples, and diagnostics do not consume room event sequences or state versions. Snapshots carry `last_sequence` and `state_version` as a baseline, without allocating a new event sequence. Playback has a separate generation as defined in [synchronization](synchronization.md).

## Stream behavior

- Authenticate before room access. Bind the stream to a room and participant. The first event is a connection hello with room session ID and last fully applied sequence. A new stream replaces the previous connection for that participant; fence commands and callbacks from the old connection.
- A request ID is scoped to its authenticated participant within a bounded room window; recognition survives stream takeover. Deduplication precedes stale-version checks so retrying with the original version returns an explicit duplicate response. A request ID is idempotent within that window. Duplicate mutation returns the original outcome or explicit duplicate response.
- Reject stale state versions for mutations requiring fresh state. Recover through the snapshot barrier below rather than applying an old command or injecting an unordered snapshot.
- Reconnect follows the recovery barrier below. A different room session or clock ID invalidates cached timelines, clock samples, request outcomes, and timers; a reopened saved room requires a fresh join.
- Heartbeat replies, headless silence detection, and bounded exponential reconnect backoff with jitter are implemented. Native lifecycle recovery and network-change integration remain pending. Clock estimation restarts when a fresh connection recovers its snapshot.
- Enforce maximum message bytes, rate limits, bounded queues, deadlines, and a single writer per stream. Transport flow control cannot be allowed to block the room actor.

## Implemented snapshot recovery

1. Send a hello requesting elapsed mode. The actor returns an immutable snapshot through sequence `S` and binds the connection to a fenced actor session.
2. The single stream writer sends the snapshot, then private `RecoveryComplete(S, state_version, playback_generation)`, then live events after `S`. Slow or closed sessions terminate without blocking the actor.
3. The Go binding validates snapshot identities and the completion marker before allowing commands. It never splices a unary snapshot into a live stream. There are no historical prepare/play/pause/seek messages to execute in this full-snapshot mode.
4. After the boundary, obtain fresh matching clock samples and reconcile the latest timeline, including newer live events received during sampling. A start requires local preparation and a usable estimate. A past scheduled start means catch up to the current predicted position.
5. Apply shared events in sequence, ignore duplicates, and reject gaps or foreign identities. Private replies must have sequence zero and never advance the shared cursor; unsequenced playback actions are rejected. The current CLI ends the failed connection on a gap/epoch error; automatic reconnect remains pending.

Queue byte, participant, and voter limits bound memory and keep a complete recovery snapshot within the 64 KiB transport budget. A test serializes a full room with maximum-size identifiers. Retained event replay is a future extension; it would require bounded history and state-only reconstruction before a recovery completion barrier. See [ADR 0013](adr/0013-elapsed-clock-and-snapshot-recovery.md).

## Design references

- [gRPC core concepts](https://grpc.io/docs/what-is-grpc/core-concepts/): stream ordering and independent bidirectional streams.
- [etcd watch guarantees](https://etcd.io/docs/v3.6/learning/api_guarantees/#watch-apis): revision-based resumability and bounded history as a design reference. This does not add etcd to the architecture.
- [ADR 0009](adr/0009-clock-recovery-and-playback.md): application recovery and generation decisions.

## Compatibility

Protocol package starts at `appljamkit.v1`. New fields are additive; field numbers are never reused. Buf breaking checks gate schema changes. State semantics and error codes receive written tests before client rollout.

## Drift observation time

Elapsed-mode drift reports carry the estimated server elapsed instant at which the position was observed. Compare expected position at that instant, not at receipt; network delay is not playback drift. Reports must match the current playback version. The actor rejects negative timestamps, observations before the playback reference, samples older than five seconds, and future timestamps beyond `min(clock_uncertainty_nanos, 50 ms)`. Receipt time still controls correction cooldowns. Legacy reports retain receipt-time behavior. See [ADR 0014](adr/0014-participant-reconnect-and-observed-drift.md).

## Demo duration and queue advancement

Queue entries may declare `duration_millis` for provider `demo` (0 means unknown, positive values up to 24 hours). Select one using `PlayRequest.queue_item_id` with an empty `track_id`. `auto_advance` defaults false and requires a queued demo selection with known duration. Legacy `track_id` selections are opaque demo IDs with unknown duration. No external catalog provider is enabled by these fields. An unsupported selection returns `UNAVAILABLE_PROVIDER`; automatic selection without a duration returns `UNKNOWN_DURATION`.

Snapshots and schedules include the selected queue ID, provider, duration, automatic-advance preference, and completion reason. Preparation events include selection metadata. `PLAYBACK_STATUS_ENDED` means the track completed, with position frozen at duration; it does not close the room. Completion consumes the exact selected queue entry if present. When opted in, the first remaining demo entry with known duration enters a new preparation generation. Unsupported or unknown-duration heads remain queued and stop advancement with an explicit reason. Empty queue/no connected participants also stop it. The actor never skips an unready next track.

Queue reordering affects the next selection; votes do not automatically reorder. A removed playing entry cannot reuse its ID until the selection ends or changes. Snapshots can recover `Ended` without starting playback. Empty play from `Ended` explicitly replays from zero, without a consumed queue binding or automatic advance. See [ADR 0015](adr/0015-demo-track-completion-and-queue-advance.md).

## Opt-in command confirmations

`ConnectHello.command_results` enables private `CommandAccepted` messages for successful user mutations. They carry the exact request ID and the resulting actor snapshot's shared sequence/version, with a private envelope sequence of zero. No-op success confirms too. Errors remain request-correlated `RoomError` messages. Existing clients that omit this bit receive their original event set. Receipt confirms acceptance in the active room, not durable persistence or guaranteed delivery; a lost response remains ambiguous and must not cause blind replay. A client should wait until its replica reaches the accepted sequence/version before issuing its next versioned mutation. Room-end/disconnect races can end the stream before a confirmation is delivered.

## Versioned drift feedback

`DriftAssessment.playback_state_version` and `observed_server_elapsed_nanos` echo the assessed report. Native controllers must fence a seek suggestion to the current playback version and epoch and reject stale observations/receipt times. An old server that omits these fields provides diagnostic feedback only; the new native controller does not infer permission to seek a newer timeline from it.

## Verified identity discovery and room name

`GetIdentity` uses the existing app JWT verifier and returns the verified participant ID and token expiry in Unix milliseconds. It does not issue tokens or implement account sign-in. Native clients discover this identity before creating/joining a room and reject a mismatched join identity. Test-only identity contexts without an expiry report zero. Older servers return `UNIMPLEMENTED`; clients must show an incompatible-server error rather than infer identity.

`RoomState.name` is additive field 14 and preserves the configured room name through full snapshots and state queries. It has no bearing on authorization or active-state persistence.

## Native invitation URI

`jamkit://join/<code>?host=<percent-encoded-host>&port=<decimal-port>` carries only a validated server endpoint and an existing admission code. The Kotlin parser bounds input to 1024 ASCII characters, accepts URL-safe codes up to 128 characters and rejects unrelated schemes/authorities, user info, fragments, extra/duplicate keys, controls and invalid endpoint/port values. Current server codes are 128-bit random values encoded as 32 hexadecimal characters. URI construction does not change their server-owned expiry or revocation.

The client treats this as navigation input. It requires an explicit authenticated, server-matched confirmation before `JoinRoom`. It never infers identity, installs trust, sends tokens or changes rooms on link arrival. This is a custom scheme; verified Android App Links need a controlled HTTPS domain and association file. See [ADR 0021](adr/0021-native-invitation-links-and-qr.md).
