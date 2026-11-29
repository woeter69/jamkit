# Android route-change timing recovery — 2026-11-28

## Scope

The local base and GitHub main still matched `04af2f02595cdef076e284f04026164a442701fd` when checked at the start of this stage. Changes remain in the local worktree. No remote workflow, release or device run was performed.

This stage adds native default-route hints, bounded callback handling, clock invalidation and an output barrier in the Android room binding. The local-player-first flow, explicit invitation confirmation, credentials, TLS policy, server endpoints and room command protocol retain their existing contracts. See [ADR 0022](../adr/0022-android-route-change-clock-invalidation.md).

## Implementation and evidence scope

- Native `ConnectivityManager` registration uses application context and an explicit main handler, with the normal manifest `ACCESS_NETWORK_STATE` permission. It runs only during a native room binding. Availability/replacement, current-network loss and later changed link properties invalidate timing. Duplicate/old-network callbacks are ignored. Callback-provided properties are defensively copied through their public Parcelable API; no synchronous connectivity getters are called inside callbacks.
- Callback bursts conflate to one pending hint. Cancellation unregisters the callback, fences late calls and joins both monitoring and audio jobs. Missing service/registration ends that hint source with a warning while retaining ordinary session transport and periodic clock sampling. It does not treat Internet validation as LAN/loopback reachability.
- The controller increments a persistent local revision and pauses the provider before awaiting a clock-reset mutex. A local barrier remains active until overlapping resets finish. Guards after suspension and before media operations reject obsolete work. Five fresh clock exchanges and the existing uncertainty policy are required before catchup. A route hint sends no room Play/Pause/Seek/queue mutation.

Deterministic controller checks cover a reset suspended across an armed deadline, overlapping route/catchup resets, fresh-sample gating and background/foreground behavior. The twelve preceding controller checks also continue to run.

Robolectric runs the three route-monitor cases and three native-binding cases on both **API 26 and API 35**, producing twelve host tests. They cover duplicate/replacement/loss ordering, defensive snapshots of a reused mutable property object, bounded bursts, actual callback registration/unregistration, native callback-to-session clock revision wiring, late callbacks, close-before-run and unavailable-service fallback. The native binding uses a silent fake provider and cancellable test stream. It does not decode media, exercise real radios or verify TLS support on those API levels.

The existing two-participant real Go/TLS integration now invalidates one participant's controller timing, observes a later clock revision and five fresh exchanges, then returns to software playback with the same accepted command ID and queue. The other participant remains playing. This checks real protocol calibration and local controller recovery without a new room playback command. Its audio providers make no sound.

## Diagnostic history

An initial compile caught use of a `LinkProperties` copy constructor that is hidden from the public SDK. Public signatures were inspected in SDK 36 and defensive copying now uses its Parcelable contract. One initial timing test constructed a server deadline using a local timestamp despite its intentional clock offset; it was corrected to map local time through the estimator, and now explicitly asserts that the start is still armed before invalidation. No production behavior was changed to satisfy that mistaken fixture.

## Final checks

Two fresh full test runs passed **131 tests each, with zero failures/errors/skips**: 58 network tests and 73 app tests. Both tasks' test outputs were explicitly cleaned for each run. `JAMKIT_GO_FIXTURE` was set to the current compiled fixture. The app total includes 20 audio/controller tests, twelve route/native-binding host cases, fourteen coordinator tests, one real Go coordinator integration, four invitation/QR model tests, three activity cases, nineteen room/invitation/QR render checks.

The final packaging command passed in 3m 15s, including debug APK, instrumentation test APK, minified unsigned release APK and lint. Lint reports **zero errors, fourteen warnings**: twelve version notices, one backup extraction-rules notice and one obsolete launcher resource qualifier. No warning suppression was added. Build/lint and host tests ran separately. No connected instrumentation was run.

The checks used JDK 21, Gradle 8.13, Android SDK 36/build-tools 35.0.0, Robolectric 4.18.1 and the pinned repository dependencies:

```sh
# Run twice with first-run XML retained before the next clean.
android/gradlew -p android :network:cleanTest :app:cleanTestDebugUnitTest \
  :network:test :app:testDebugUnitTest --no-daemon --console=plain
android/gradlew -p android :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

Evidence: [first test log](2026-11-28-route-tests-first.txt), [repeat test log](2026-11-28-route-tests-repeat.txt), [Android build/lint log](2026-11-28-route-android-build.txt), [per-class counts and XML inventory](2026-11-28-route-checks.json), [APK hashes/sizes](2026-11-28-route-artifacts.json), [source hashes/sizes](2026-11-28-route-sources.json), [SDK signatures](2026-11-28-route-sdk-signatures.txt), and [initial copy-constructor compile diagnostic](2026-11-28-route-initial-compile.txt). XML test names include explicit API 26 variants and the API 35 cases. No new UI layout/capture or physical audio result is claimed.

## Remaining gates

These are JVM/Robolectric and loopback control checks, not a real Android network handover or audio benchmark. The user has no device or accelerated runner; the earlier software-emulator startup ANRs remain unresolved. No connected instrumentation, Wi-Fi/cellular/VPN switch, native Media3 focus/output measurement, background execution or suspend test was run here. Existing native visual finish capture gates remain open.

The callback is a timing hint, not a new transport-recovery engine. Existing bounded gRPC/session retries remain; a long outage can exhaust them, and a later network callback does not revive that terminal session. Long-outage recovery/UI and actual network switches remain unfinished. Server suspend handling, production sign-in and secure durable credentials, Apple clients, MusicKit capability/policy checks, production telemetry and deployment/release validation remain open. No MusicKit behavior or audible alignment is claimed.

Backend source and wire schemas were unchanged in this stage. The preceding [room UI record](2026-11-28-room-ui.md) contains the latest full Go/PostgreSQL/race/vet checks. The native route layer's real Go interoperability checks are included in the fresh Android test runs described here.

Subsequent stage: the [explicit retry record](2026-11-29-explicit-retry.md) implements transient-exhaustion recovery on the same session; physical outage/process behavior remains unverified.
