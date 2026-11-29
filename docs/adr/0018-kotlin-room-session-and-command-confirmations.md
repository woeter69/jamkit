# ADR 0018: Kotlin room sessions and opt-in command confirmations

Status: Accepted; implemented control-session stage. Native UI/audio integration remains unfinished.

## Context

The Kotlin transport could carry typed messages but did not own recovery, cursor validation, connection lifetimes, or mutation outcomes. Successful stream mutations had no response tied to their request IDs. Inferring success from the next broadcast is unsafe when several participants act concurrently or a valid command changes nothing. Existing Go clients must retain their stream behavior.

## Decision

- Add `ConnectHello.command_results` and private `ServerEvent.command_accepted`. A client explicitly requests confirmations. A successful user mutation returns its request ID plus the actor result's shared sequence and room version. The private envelope has sequence zero and the same clock/room-session identity as the stream. A no-op also confirms; rejected commands keep their existing correlated errors and never confirm. The response queue remains bounded. This is an in-memory acknowledgement, not durable execution history or a promise of delivery during disconnection/room closure.
- Add `TrackPrepare.auto_advance` so the native preparation replica preserves that server setting before a schedule arrives. Default false retains existing behavior.
- Leave confirmations disabled for existing clients. No existing field numbers or enum values change. Regenerate Go and Kotlin contracts from the shared schema. The Go room actor's authorization, optimistic version checks, duplicate-request handling and request window remain authoritative; this adds no automatic command replay.
- Add a single-use Kotlin `RoomSession`, launched in a caller-owned coroutine scope. It owns its stream and bounded outgoing queue, not the shared transport channel. Explicit close, caller cancellation, terminal authentication/admission errors and room end release the stream. Heartbeats, recovery deadline, server-silence deadline and command deadline bound stalled connections. Retry transient transport/protocol failures with capped jitter and a total reconnect budget that does not reset during flapping. Never retry terminal authentication or permission failures automatically.
- A connection starts with a full snapshot followed by its exact recovery boundary. Validate room/clock/session identities, envelope agreement, unsigned sequence continuity and version order, private/shared event classes, schedule generations and playback bounds. Ignore duplicate shared events. An invalid epoch, gap or boundary cancels the connection and requires a new snapshot. New connections discard unsent signals and reconstruct from the authoritative snapshot, including changed epochs. Within the same clock and room-session identity, a recovery snapshot cannot regress below an observed cursor/version or a received acceptance; a changed epoch needs a fresh boundary but can restart its cursor.
- Expose the latest immutable replica through StateFlow. Apply presence, queue, host, permission and playback events before publishing state. Because StateFlow conflates updates, it is a current-state API, not an ordered event log. `latestPrivateEvent` is diagnostic/latest-value data; a future clock estimator must process replies in the receive path rather than assume the UI observes every update.
- Allow one user mutation in flight. Generate its request ID, stamp the current room version and epoch, and refuse commands before recovery or while pending. A successful acknowledgement waits for the local shared cursor/version to catch up before permitting the next mutation. Correlate errors by request ID. If the connection fails before a result arrives, mark the command uncertain and never replay it. After recovery, require an explicit decision against that recovered state before a new mutation. If an acceptance already arrived, preserve that known acceptance even when catchup requires reconnecting.
- Permit only clock, readiness and drift signals through the separate stamped signal API. Discard signals across reconnection; they must be regenerated for the new timeline. Do not couple these operations to Media3 or enable synchronized playback in this stage.

## Consequences and remaining work

The native control model can recover and track commands independently of rendering or audio. Kotlin JVM tests cover ordering, ambiguity, bounds and lifecycle; the real Go interoperability check also runs the Kotlin session through a confirmed permission mutation. Existing Go streams remain compatible without the new opt-in bit.

Android TLS-provider initialization, identity/token provisioning, connection UI, native audio/clock integration, network-change handling, background policy, native device testing, Apple clients and the MusicKit gate remain open. On Android, inject an elapsed-realtime clock when connecting the session to platform synchronization/lifecycle code. No audible alignment or native runtime claim follows from JVM tests.

Sources reviewed 2026-11-28: [Kotlin StateFlow](https://kotlinlang.org/api/kotlinx.coroutines/kotlinx-coroutines-core/kotlinx.coroutines.flow/-state-flow/), [bounded coroutine channels and cancellation](https://kotlinlang.org/api/kotlinx.coroutines/kotlinx-coroutines-core/kotlinx.coroutines.channels/-channel/), the existing Go recovery implementation, and the [TLS transport ADR](0017-kotlin-protocol-and-tls-transport.md).

## Subsequent integration

[ADR 0020](0020-android-room-ui-and-development-connection.md) adds the debug development connection, selected-certificate trust, verified identity, provider initialization and room UI/lifecycle ownership. The integration boundaries described above record this earlier stage. Production sign-in and native device/audio validation remain open.
