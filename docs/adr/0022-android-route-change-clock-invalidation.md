# ADR 0022: Android route-change timing invalidation

Status: Accepted; implemented. Host/API and device evidence are reported separately.

## Context

Android room binding already pauses on background transitions and resamples on foreground return, but it had no native network-route hints. An armed start or fresh timing estimate could survive a default-network handover. Resetting clock samples can suspend while the session mutex is busy, so pausing the provider alone does not fence an older coroutine from arming it again. The local demo must remain usable without Internet validation, including LAN and loopback development rooms.

## Decision

- Collect `ConnectivityManager.registerDefaultNetworkCallback` only while the native room binding runs. Use the application context and a main-thread callback handler, available at the existing minimum API 26. Declare the normal `ACCESS_NETWORK_STATE` permission. The local-player-first flow does not start this room monitor or add a runtime permission prompt.
- Treat callbacks as timing hints, not proof of server reachability. Do not gate LAN/loopback playback on `NET_CAPABILITY_VALIDATED`, inspect synchronous connectivity getters inside callbacks, bind the process to a network, or change the configured endpoint/trust/credentials.
- Emit on first/default-network availability, replacement and loss of the current network. Ignore duplicate availability and late loss/property notifications for an older network. Defensively copy callback-provided `LinkProperties` through its public Parcelable contract. Ignore its initial/unchanged snapshot; invalidate on later changes. A conflated channel bounds bursts while clock resetting is suspended. No route metadata is persisted or logged.
- Add a local timing barrier to the playback controller. Increment a persistent local revision and pause/cancel output before awaiting clock reset. Keep the barrier until all overlapping resets finish. Guard preparation completion, starts, seeks and post-suspension drift work against changed foreground, timing, connection and playback identity. Returning from an obsolete action must not terminate the controller. Explicit catchup uses the same barrier.
- A route hint resets existing session estimates, pending probes and prior drift feedback. The controller waits for the existing five-fresh-exchange and uncertainty policy before scheduling/catching up. It sends no room Play/Pause/Seek/queue mutation as a consequence of a route hint. Existing generation, timestamp and correction-age limits remain in force.
- Register/unregister through a lifecycle-owned callback flow; close/cancel the binding joins its monitor and audio jobs. Late callbacks are fenced. If registration/service access fails, log one warning for that binding and retain periodic clock sampling and transport behavior. Do not fail a working local/LAN room solely because this hint source is unavailable.

## Consequences and limits

This adds native route-hint integration and conservative local timing recovery. It does not replace gRPC's transport recovery, reset retry budgets, replay uncertain commands, revive an already exhausted session, rotate identities, or implement server-suspend recovery. A prolonged outage can still exhaust the bounded room-session retry policy; that remains a separate recovery/UI requirement.

Deterministic tests cover a suspended reset across an armed deadline, overlapping resets, foreground policy and calibration. Host tests exercise callback deduplication, replacement/loss ordering, property snapshots, bounded bursts, native binding registration/unregistration, late callbacks, close-before-run and unavailable-service fallback on API 26 and 35. They use a silent fake provider and a cancellable test stream. Actual Kotlin/Go interoperability separately checks new calibration and unchanged playback command/queue after a controller route hint. Neither setup changes a physical network or measures audio.

See the [validation record](../validation/2026-11-28-route-changes.md). Actual Wi-Fi/cellular/VPN transitions, OS callback delivery, radio/network interruptions, Media3 timing, background execution and audible alignment still need supported hardware.

## Sources

Reviewed 2026-11-28: [NetworkCallback ordering and callback safety](https://developer.android.com/reference/android/net/ConnectivityManager.NetworkCallback), [ConnectivityManager registration/permission](https://developer.android.com/reference/kotlin/android/net/ConnectivityManager), and [LinkProperties/Parcelable](https://developer.android.com/reference/android/net/LinkProperties). Public signatures were also inspected in the installed SDK 36. The current [Apple agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) was rechecked; this change uses original demo audio and leaves MusicKit disabled.

Subsequent stage: [ADR 0023](0023-explicit-recovery-after-retry-exhaustion.md) adds explicit transient-exhaustion recovery on the same runner. Route hints still do not reset retry budgets automatically.
