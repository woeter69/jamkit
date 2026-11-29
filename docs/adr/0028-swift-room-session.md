# ADR 0028: Swift room-session ownership and confirmed outcomes

Status: Accepted; control-session implementation. Native timing/audio and Apple platform evidence remain separate gates.

## Context

The Swift transport supplied scoped RPCs and a validated replica, but applications still had to own stream attempts, buffers, confirmations, deadlines and reconnects. A new native room UI must not replay a command whose response was lost, infer success from a matching snapshot, or lose an acknowledged recovery floor during an outage.

## Decision

- Add an actor-owned `RoomSession` in `JamkitNetwork`, using `JamkitCore.RoomReplica`. A `RoomTransport` abstracts one cancelable, joined stream attempt; `JamRPCClient` supplies the real adapter. The public session is single use. Its owner awaits `run()` and cancels it or awaits `close()` when leaving. Close publishes Closing, stops further submissions, cancels and joins attempt work, then finishes state subscriptions.
- Each attempt owns one bounded oldest-first outgoing stream, one receive path and a 25 ms watchdog/heartbeat task. Default capacity is 32 (allowed 1–128). Detect failed enqueue instead of silently treating a dropped command as submitted. Fence callbacks with an attempt UUID, cancellation checks and an output barrier. Join failed RPC/timer work before another attempt starts.
- Keep at most eight state subscribers, each with only its latest snapshot buffered. Slow views cannot block event validation or mutate the actor's state. Subscriptions finish on terminal session exit. `latestPrivateEvent` is diagnostic; it is not a reliable clock-sample stream.
- Send an elapsed-mode, command-results Hello carrying the last observed cursor/clock/session. Require a matching full snapshot and explicit recovery completion before commands or provider signals. Reject same-epoch snapshot regressions against both observed state and acknowledged command floors. Do not Create/Join again or replay an old outgoing queue during recovery.
- Admit at most one pending mutation, assigning a fresh UUID and current epoch/version. Bound input at 60 KiB, then enforce 64 KiB after stamping. Readiness/clock/drift signals carry no request ID and are discarded with the failed attempt. Ready means control recovery is complete; clock calibration, provider readiness and actual audio are separate.
- A matching private acknowledgement establishes a recovery floor immediately, but the pending command becomes usable as Accepted only after the shared replica catches up through both cursor and version. On disconnect, a known acknowledgement remains Accepted even if catchup was interrupted, while unknown outcomes become Uncertain. Keep that floor and uncertainty through automatic/manual recovery. Require explicit review by matching request ID after Ready before admitting another mutation; never infer acceptance from queue contents.
- A second acknowledgement cannot regress either field of an already known acknowledgement, and a rejection cannot contradict it while catchup is pending. Treat either as a protocol failure while preserving the known Accepted outcome/floor. Apply the same invariant to Kotlin; regression tests exposed both defects there as well.
- Default recovery/command deadlines are ten seconds, silence fifteen seconds and heartbeat five seconds, with validated bounded configuration. Use a retained ContinuousClock origin for elapsed counters and reject backward/overflowed progress. Sampling/deadline constants still require device evidence.
- Automatic reconnects are bounded per round (default eight), with capped jittered backoff. Reaching Ready does not reset that budget. Transient exhaustion parks the same runner without active RPC or timer tasks. One explicit `retryConnection()` starts another bounded round, retaining floors/outcomes. Authentication, permission and unavailable-room failures are terminal; exhausted protocol recovery cannot be manually bypassed. Close and cancellation also interrupt backoff/parking.

## Consequences

Room state and outcomes remain in memory. Process death, a new actor, authentication replacement or a restarted server do not restore an active room or a durable command journal. A new stream alone does not authorize replay. Applications must retain and review uncertainty at the appropriate ownership boundary.

This stage implements room controls and recovery, not automatic clock sampling, drift interpretation, a provider scheduler, SwiftUI or audio. The existing POSIX transport is verified on Linux; Transport Services and Apple SDK/device behavior remain open. Future timing logic must consume probes in the session receive path and share a local clock with its provider, rather than relying on conflated view updates.

## Evidence and sources

Fake transports and injected elapsed counters cover state, capacity, deadlines, uncertainty, floors, retry bounds, stale callbacks and joined cleanup. A real Go/TLS test runs two session actors, loses a real vote acknowledgement at the receive boundary, exhausts retries, performs an offline and a successful explicit round, and verifies one vote plus preserved uncertainty before room end. This is software fault injection, not a physical outage or audio measurement. See the [validation record](../validation/2026-11-29-swift-session.md).

Reviewed 2026-11-29: [Swift cancellation handlers](https://developer.apple.com/documentation/swift/withtaskcancellationhandler(operation:oncancel:isolation:)), [AsyncStream buffering](https://developer.apple.com/documentation/swift/asyncstream/continuation/bufferingpolicy), [ContinuousClock](https://developer.apple.com/documentation/swift/continuousclock), pinned gRPC runtime cancellation behavior, [ADR 0018](0018-kotlin-room-session-and-command-confirmations.md), and [ADR 0023](0023-explicit-recovery-after-retry-exhaustion.md). MusicKit remains behind its existing policy gate.
