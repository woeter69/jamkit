# Synchronization design

## Time model

The server owns an authoritative playback timeline: track ID, position in milliseconds, status, reference server time, scheduled start, and state version. Timestamps exchanged across the network use a defined server wall-clock representation. Each client maps that timeline to its own monotonic clock; monotonic epochs on different devices are never compared directly.

For a four-timestamp exchange, T1 is client send, T2 server receive, T3 server send, and T4 client receive:

```text
RTT = (T4 - T1) - (T3 - T2)
offset = ((T2 - T1) + (T3 - T4)) / 2
```

Clients retain a bounded sample window, prefer low-delay samples, reject high-delay outliers, and estimate offset, uncertainty, jitter, and drift over time. Pair wall-clock samples with local monotonic instants. Resample after sleep, clock jumps, reconnect, or network switch. Uncertainty must increase when samples age.

## Scheduling state machine

`Idle -> Preparing -> Scheduled -> Playing -> Paused/Buffering -> Ended`. A permitted command creates a new preparation generation. Participants prepare their local provider and acknowledge readiness or failure. The server waits until a bounded readiness deadline, selects a future start using observed RTT, jitter, uncertainty, and preparation measurements, then emits a versioned schedule. Unready clients do not indefinitely hold the room. A late join receives the current timeline and begins at a feasible position. Duplicate or superseded generations cannot start playback.

Expected position at server time `t` is `base_position + max(0, t - reference_time)` while playing, clamped to track duration. Pause and seek create new state versions and references. Clients report provider position and status. Reported position differs from audible output timing; those are measured separately.

## Drift policy

Initial experimental bands: below 50 ms ignore; 50–150 ms observe; 150–500 ms correct only after persistence and if provider supports it; above 500 ms consider seeking. Apply hysteresis, cooldown, and correction budgets to avoid oscillation. Never manipulate protected audio or assume playback rate control. Expose uncertainty and unsupported correction capability in diagnostics.

The Go room actor now emits a versioned `Playing` state at the scheduled deadline. Its drift policy compares a participant's reported position with the server timeline, rejects stale versions, and returns `Ignore`, `Observe`, or `SuggestSeek`. Medium drift requires three same-direction reports; suggestions have a five-second cooldown and require seek capability with at most 50 ms reported clock uncertainty. The server does not perform a seek. These thresholds and provider-reported positions have not been validated against audible output.

## Failure cases

Buffering, provider failure, unavailable catalog track, suspend, lost packets, late event, and host disconnect produce explicit state transitions. Host migration follows deterministic server rules, with an audit event. Failed participants may become unsynchronized without blocking others. Reconnection invalidates uncertain schedules and fetches a fresh timeline as needed.
