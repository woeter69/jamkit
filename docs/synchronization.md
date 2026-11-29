# Synchronization design

The Go network path now uses elapsed nanoseconds, explicit server-clock and room-session identities, a completed snapshot recovery boundary, and bounded aged clock estimates. The Go participant, load generator, and TLS loopback demo use these fields. The deterministic in-process demo remains a virtual clock calculation. Actual provider timing, adaptive lead time, server suspend behavior and native/device validation remain unfinished. See [ADR 0013](adr/0013-elapsed-clock-and-snapshot-recovery.md) and [status](status.md).

## Time model

The server owns an authoritative playback timeline: track ID, position in milliseconds, status, reference server time, scheduled start, and state version. Scheduling timestamps are signed 64-bit nanoseconds elapsed from a process-local monotonic origin, accompanied by a random `clock_id`. They are not UTC timestamps. In Go, retain the original `time.Now()` value and compute elapsed durations with `time.Since(origin)`; do not serialize a `time.Time` and expect its monotonic reading to survive. UTC is separate metadata for logs and durable records.

Each active room has a random `room_session_id`, distinct from a saved room ID. A new server process loses active rooms. The target behavior on a detected server clock discontinuity is to end affected room sessions; reopening creates new session IDs and, for a new clock origin, a new clock ID. Clients reject schedules from other sessions or clock IDs. The standalone server now latches detected wall/elapsed discontinuities and exits with an error, immediately closing gRPC and canceling active rooms. Admission, stream boundaries, readiness and an idle 100 ms monitor share the guard. Restart must be supplied externally; there is no in-process clock rotation. Physical suspend and supervised restart remain deployment-validation gates. See [ADR 0024](adr/0024-server-clock-discontinuity-shutdown.md).

For a four-timestamp exchange, T1 is client send, T2 server receive, T3 server send, and T4 client receive. T1/T4 use one client monotonic origin and T2/T3 use one server origin. The offset estimates the mapping between those origins; raw timestamps from different origins are never treated as directly comparable instants. Each probe has a unique ID echoed in the reply. Capture T2 at application receive and T3 immediately before the stream send; queued send delay remains part of measured uncertainty.

```text
RTT = (T4 - T1) - (T3 - T2)
offset = ((T2 - T1) + (T3 - T4)) / 2
```

Clients retain a bounded sample window, prefer low-delay samples, reject high-delay outliers, and estimate offset, uncertainty, jitter, and drift over time. Discard unmatched, duplicate, expired, or wrong-clock replies and invalid timestamp order or negative-delay samples. Resample after sleep, reconnect, or network switch. Uncertainty must increase when samples age. Unequal forward and return delays bias the midpoint estimate; low RTT alone does not prove clock accuracy. The Go estimator retains 16 exchanges, times out probes after two seconds, expires samples after ten seconds, and adds an experimental 200 ppm aging allowance. Those constants are assumptions requiring device measurements. Tests cover asymmetric delay, aging, expired and mismatched probes, overflow, and a simulated stopped elapsed clock. The participant resamples periodically while waiting and conservatively invalidates its pending start when wall and elapsed progress differ by more than 250 ms. Actual sleep/network-switch recovery still needs platform validation.

Demo completion and opt-in ordered queue advancement now use declared durations and queue entry identities. Unknown-duration selections do not infer an end time. These durations are control-path metadata, not measured audio. See [ADR 0015](adr/0015-demo-track-completion-and-queue-advance.md).

## Scheduling state machine

Room states are `Idle`, `Preparing`, `Scheduled`, `Playing`, `Paused`, and `Ended`. Buffering and provider failure are participant states. They do not pause the room timeline automatically. `Ended` means the selected track has ended; room closure is a separate lifecycle event.

Every accepted playback-changing command, excluding duplicate requests and no-ops, increments a `playback_generation`, cancels prior preparation/deadlines, and creates a new timeline version. Queue edits and presence changes may advance room state version without canceling playback. Readiness and schedules carry room session, clock ID, generation, track ID, and target position; the server rejects obsolete acknowledgements. Clients cancel local timers on generation changes and check generation again when a timer fires. A live schedule is installed at most once per generation.

| Trigger | Result and rule |
| --- | --- |
| Play/select from Idle or Ended; resume from Paused | Enter Preparing at zero for a new track or at the frozen resume position. |
| Select a new track from any other state | Supersede the generation; enter Preparing at zero and stop the previous local playback when preparation is applied. |
| Seek during Preparing, Scheduled, or Playing | Supersede the generation; enter Preparing at the clamped target position. Stop the previous local playback when the new preparation is applied. |
| Seek while Paused | Stay Paused at the clamped target; resume requires preparation. |
| Pause during Preparing, Scheduled, or Playing | Cancel pending starts; enter Paused at the preparation target or predicted playing position at command acceptance. |
| At least one participant ready, and either all required participants ready or readiness deadline reached | Enter Scheduled with a future start. The current Go actor uses configured fixed lead time; choosing it adaptively from measurements remains a target. The required set is captured at preparation; departures remove members and late joins do not extend the deadline. |
| Readiness deadline with zero ready participants | Enter Paused at the preparation target and publish preparation failure. No automatic retry loop. |
| Scheduled deadline | Server enters Playing; only prepared clients with a valid clock mapping execute the matching schedule. |
| Participant buffers, fails, or misses start | Room continues. Mark that participant unsynchronized; it prepares locally and catches up to the current timeline when feasible. |
| Track duration reached | Enter Ended and cancel that generation's timers. Automatic queue advance, if enabled, creates a new preparation generation. |

Unready clients do not indefinitely hold the room. Late joins and recovered participants prepare locally, predict position for their feasible local start, and never restart the room schedule. If preparation, seek, or clock accuracy is insufficient, remain unsynchronized and expose the reason. Duplicate or superseded generations cannot start playback.

Repeated play while Preparing, Scheduled, or Playing and repeated pause while Paused are no-ops. Commands lacking a selected track or a defined transition return a structured invalid-state error.

Expected position in milliseconds at server time `t` is `base_position_ms + max(0, t_ns - reference_time_ns) / 1_000_000` while playing, clamped to track duration. At scheduled start, the reference time is the scheduled deadline, even if an actor callback runs late. Pause and seek create new state versions and references. Clients report provider position and status. Reported position differs from audible output timing; those are measured separately.

## Drift policy

Initial experimental bands: below 50 ms ignore; 50–150 ms observe; 150–500 ms correct only after persistence and if provider supports it; above 500 ms consider seeking. Apply hysteresis, cooldown, and correction budgets to avoid oscillation. Never manipulate protected audio or assume playback rate control. Expose uncertainty and unsupported correction capability in diagnostics.

The Go room actor now emits a versioned `Playing` state at the scheduled deadline. Its elapsed-mode drift policy compares a participant's reported position with the server timeline at the report's observation instant, validates report age/future bounds, rejects stale versions, and returns `Ignore`, `Observe`, or `SuggestSeek`. Medium drift requires three same-direction reports; suggestions have a five-second cooldown and require seek capability with at most 50 ms reported clock uncertainty. The server does not perform a seek. These thresholds and provider-reported positions have not been validated against audible output.

## Failure cases

Buffering, provider failure, unavailable catalog track, suspend, lost packets, late event, and host disconnect produce explicit state transitions. Host migration follows deterministic server rules, with an audit event. Failed participants may become unsynchronized without blocking others. Reconnection invalidates uncertain schedules and fetches a fresh timeline as needed.

## Design references

- [Go monotonic clock semantics](https://pkg.go.dev/time#hdr-Monotonic_Clocks): elapsed time, serialization, and suspend limitations.
- [RFC 5905, section 8](https://www.rfc-editor.org/rfc/rfc5905.html#section-8): four-timestamp offset/delay estimation. This protocol borrows the estimator; it does not implement NTP or inherit its accuracy claims.
- [ADR 0009](adr/0009-clock-recovery-and-playback.md): project decisions for clock identity, recovery, and playback transitions.

The headless participant now implements bounded stream reconnect and full snapshot recovery with fresh clock samples. It cancels timers from the old attempt, defers readiness until recovery completes, reconciles confirmed bootstrap state, and stops on ambiguous mutation outcomes. See [ADR 0014](adr/0014-participant-reconnect-and-observed-drift.md).

## Kotlin/native binding stage

Kotlin now processes matched probes in the room receive loop and publishes bounded, aged estimates independently of UI StateFlow consumption. A native demo playback controller waits for five fresh exchanges and a configurable experimental uncertainty limit (50 ms by default), cancels obsolete preparation/starts, catches up from current snapshots and uses timestamped provider observations. Drift feedback now echoes playback version and observation time; the controller rejects old-version or stale recommendations and counts software seek requests separately from output validation. `AndroidJamPlayback` binds one Android elapsed clock to the session and media adapter. Debug development connection/lifecycle UI is wired through [ADR 0020](adr/0020-android-room-ui-and-development-connection.md). Native default-route callbacks now fence local output and reset timing through [ADR 0022](adr/0022-android-route-change-clock-invalidation.md); explicit transient-exhaustion recovery is implemented in [ADR 0023](adr/0023-explicit-recovery-after-retry-exhaustion.md), preserving floors and uncertainty. Physical handovers/long outages, process behavior, real suspend behavior and audio measurements remain open.

Swift now has an actor-owned control session with completed-snapshot recovery, epoch/cursor fencing, known-command floors, bounded reconnect rounds and explicit uncertainty review. It processes the real Go stream independently of conflated view updates. Matched elapsed-clock sampling and bounded aged estimates now follow the Kotlin estimator contract: five fresh initial exchanges, periodic probes, sixteen retained exchanges, two-second probe timeout, ten-second sample expiry and experimental 200 ppm aging. Fresh counts/estimates/revisions are independent of room readiness, and callers must recheck cached estimates before use. Reconnect, resampling and closure invalidate published timing. The session rejects backwards clock reads before enqueueing commands. Provider scheduling, drift consumption and native Apple lifecycle/route integration remain unfinished. Both Swift and Kotlin also reject a regressing second acknowledgement or a rejection contradicting known acceptance while shared catchup is pending. See [ADR 0028](adr/0028-swift-room-session.md) and [ADR 0029](adr/0029-swift-clock-sampling.md).
