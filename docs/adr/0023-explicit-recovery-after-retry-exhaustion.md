# ADR 0023: Explicit recovery after retry exhaustion

Status: Accepted; implemented. Native device evidence remains separate.

## Context

The native room session bounded automatic reconnects, but exhausting that budget ended its runner and playback binding. Leaving and constructing a new session could discard the in-memory command outcome and confirmed recovery floor. A long transient outage needs an explicit recovery path that preserves this state and does not replay commands whose result was lost.

## Decision

- Add `WaitingForRetry` for exhausted transient transport, timeout or outgoing-pressure failures. Cancel the failed RPC, heartbeat and watchdog before entering it. Keep the single-use session runner parked on a bounded wake channel, retaining room snapshot, cursor, command uncertainty and confirmed-command floor. No RPC is started while parked. The shared client channel and native binding remain owned until leave/close.
- `retryConnection` admits one explicit bounded round only from this state. Atomically move to Reconnecting before returning success so repeated clicks cannot enqueue multiple rounds. Reset the per-round attempt allowance while retaining cumulative reconnect diagnostics and a separate manual-round count. Success/flapping does not automatically reset a round's allowance. Route callbacks and clock resampling do not wake the parked session.
- Reuse the same session and identity. Start a new stream with the known clock/session/cursor, recover a validated full snapshot and resample. Do not recreate a room, repeat JoinRoom, replace credentials/trust, or replay the old outgoing queue. Preserve an uncertain result until explicit review after Ready. Preserve known acknowledgements and their snapshot floor across the parked interval.
- Authentication, permission and unavailable-room errors remain terminal. Protocol/integrity failures remain terminal after their existing bounded automatic attempts; explicit recovery cannot bypass those checks. Close/cancellation interrupts parking and discards any queued wake. Expired credentials require the existing explicit reconnection/sign-in boundary.
- Keep the native playback controller and route monitor alive while transient recovery is parked. Local output stays paused/disconnected until the session is Ready and the existing fresh-clock policy permits catchup. Recovery sends no automatic Play/Pause/Seek/queue mutation.
- Show a native Reconnect action on Jam and on Listen. Listen opens Jam after invoking recovery so the current queue and uncertain outcome can be reviewed. Uncertain/fatal states on Listen also link to Jam review. Show progress only while a connection/recovery attempt is active, keep leave available, and enable uncertain-result acknowledgement only after Ready. Preserve native Material controls, semantic colors and minimum touch spacing.

## Consequences and evidence

A transient outage no longer forces a fresh model that loses recovery knowledge. Parking retains the room's bounded in-memory state and a native route registration; it does not guarantee process survival, server room persistence or credential validity. The server can expire/end the room or reject an expired token, in which case recovery remains terminal. No persistent credential or command journal is added.

Deterministic checks cover bounded rounds, flapping, no background retries, duplicate admission, close/wake ordering, uncertainty, accepted snapshot floors and terminal errors. Native UI checks cover explicit actions, progress, disabled review before recovery, Listen navigation and dark large text. Real Go/TLS interoperability drops a real command acknowledgement at the client stream boundary, verifies server effect, exhausts the budget, retries while offline, then recovers without duplicate mutation and requires explicit review. This is client fault injection, not a physical network/audio result.

See the [validation record](../validation/2026-11-29-explicit-retry.md). Physical long outages, Android process/background behavior, radio handovers and audible output still need supported devices. Production sign-in/token refresh, server suspend handling, Apple clients and MusicKit remain unfinished.

## Sources

Reviewed 2026-11-28: [gRPC retry semantics](https://grpc.io/docs/guides/retry/), [Android coroutine lifecycle](https://developer.android.com/topic/libraries/architecture/coroutines) and [coroutine cancellation](https://developer.android.com/kotlin/coroutines/coroutines-best-practices). The implementation continues to disable transport mutation retries and keeps recovery in the room-session layer. The current [Apple agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) was rechecked; MusicKit remains disabled and this stage uses original demo media.
