# ADR 0029: Swift managed elapsed-clock sampling

Status: Accepted; portable estimator and receive-loop integration implemented. Native provider scheduling and Apple platform validation remain open.

## Context

The Swift control session can recover a room but cannot map server schedules into a local elapsed-time origin. Conflated view subscriptions may skip replies. The existing Go and Kotlin estimators establish a bounded software contract; they do not establish audio output accuracy.

## Decision

- Add a Sendable value `ClockWindow` to `JamkitCore`, owned by the session actor. Match one pending probe by clock identity, unsigned probe ID and echoed local send timestamp. Reset removes pending work and samples while preserving IDs. Unknown/duplicate replies leave a newer pending probe untouched; malformed matched replies fail the attempt. Probe IDs never wrap.
- Validate nonnegative elapsed timestamps, four-timestamp order, server processing duration, local round trip and checked arithmetic. Retain at most sixteen exchanges, select the faster half, time out probes after two seconds and expire exchanges after ten seconds. Average offsets without summing full timestamps; include half the largest selected RTT, maximum offset deviation, one nanosecond of quantization allowance, and an experimental 200 ppm aging allowance in uncertainty. Age uncertainty again when using a retained estimate or extrapolating an older provider observation. These constants match the current Kotlin contract and require device measurements.
- Sample by default inside `RoomSession`, after completed snapshot recovery. Collect five fresh exchanges initially, then send a probe approximately once per second. Allow one pending exchange and use the existing bounded outgoing stream. A failed enqueue terminates the attempt with outgoing pressure; it never counts as a sent probe. Process replies synchronously within the actor before publishing state. The existing 25 ms watchdog reevaluates cached timing every 250 ms while active, so estimates can expire without incoming messages or observers. These intervals are cooperative software targets, not real-time guarantees.
- Expose `clock`, `clockSamples` and `clockRevision` separately from control readiness. `clockSamples` counts all fresh exchanges; `ClockEstimate.samples` counts the selected faster half. A non-nil estimate may have fewer than five exchanges. Consumers must separately enforce preparation/quality requirements and recheck `fresh(at:)` and `uncertainty(at:)` using the same local clock origin before acting. A cached snapshot is insufficient evidence for output readiness.
- `resampleClock()` is accepted only for an active Ready session with managed sampling. It clears timing and increments the revision; the next poll begins calibration. Reconnect, failure, closure and room end also clear published timing. External clock signals are rejected while managed sampling is enabled. Disabling sampling permits diagnostic raw probes but produces no managed estimate.
- Use the existing process-local `ContinuousClock` default; it advances during system sleep. A future provider binding must inject one shared elapsed-time source into both session and provider observations. Instants from independently chosen origins are not interchangeable. Validate all session clock reads against the prior observation, including across attempts. A backwards/invalid reading closes the current attempt; command submission validates its timestamp before enqueueing so no untracked mutation can escape.

## Consequences

Swift can now calibrate and resample against the real Go TLS service without relying on UI collection. Linux deterministic tests cover estimate math, bounds, uncertainty aging, probe matching, malformed replies, expiry, resampling, reconnects, disabled sampling, outgoing pressure and backwards clock readings. The real Go test collects five exchanges, resamples, collects five more and ends the room, with joined session/client tasks.

No native provider, output scheduling, readiness binding, drift feedback consumer, lifecycle/route adapter, SwiftUI app, Keychain implementation or Apple platform build is added. Sampling uses application timestamps and includes stream/queue delay; it does not measure DAC latency or prove clock asymmetry assumptions. Physical suspend/network changes and audible alignment remain separate checks. MusicKit remains disabled behind its existing policy/capability gate.

## Sources

Reviewed 2026-11-29: existing [Kotlin decision](0019-kotlin-clock-and-demo-playback-binding.md), Go/Kotlin estimator sources, [synchronization contract](../synchronization.md), Apple's [ContinuousClock](https://developer.apple.com/documentation/swift/continuousclock) and [sleep API](https://developer.apple.com/documentation/swift/continuousclock/sleep(until:tolerance:)). The current [Apple Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) and [MusicKit documentation](https://developer.apple.com/documentation/musickit) were rechecked; this stage does not establish permission or capability for distributed Apple Music playback.
