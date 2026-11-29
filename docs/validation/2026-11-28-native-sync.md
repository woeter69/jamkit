# Native demo synchronization core — 2026-11-28

## Scope

Kotlin elapsed-clock estimation in the room receive loop, a provider-neutral demo playback controller, and an Android binding that supplies one elapsed-realtime clock and the media owning dispatcher. See [ADR 0019](../adr/0019-kotlin-clock-and-demo-playback-binding.md).

The current ViewModel and Jam screen do not construct this binding yet. No Android connection flow, device output, visual approval or audible-alignment result is claimed. The initial Listen-first local-demo flow remains.

## Commands and environment

JDK 21, pinned Gradle 8.13/AGP 8.13.2/Kotlin 2.2.21, SDK platform 36 and build tools 35.0.0, with the local writable tool/cache environment from the [Android record](2026-11-28-android.md). The current-source ephemeral Go TLS fixture was rebuilt before the real wire test.

```sh
export JAMKIT_GO_FIXTURE="$PWD/.tooling/jamkit-android-fixture"
android/gradlew -p android :network:test :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:testDebugUnitTest :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

A final repeat of `:network:test :app:testDebugUnitTest` includes the additional asymmetric-delay assertion after the APK build. Production sources are the same. The release APK is unsigned. Generation is forced separately and compared with SHA-256 hashes.

## Results and artifacts

**49 network tests and 17 app JVM tests passed, with zero skipped tests.** The app total includes twelve fake-provider synchronization tests and five original-audio/catalog tests. The debug APK, connected-test APK and unsigned minified release APK built successfully. App lint reported **0 errors and 13 warnings**; [lint summary](2026-11-28-native-sync-lint.json). Test-only certificate-helper deprecation warnings remain too.

[Android build log](2026-11-28-native-sync-android-build.txt), [final test repeat](2026-11-28-native-sync-tests.txt), [APK sizes/checksums](2026-11-28-native-sync-artifacts.json).

| Suite | Tests |
| --- | ---: |
| [AccessTokensTest](2026-11-28-native-sync-AccessTokensTest.xml) | 4 |
| [ClockWindowTest](2026-11-28-native-sync-ClockWindowTest.xml) | 9 |
| [GoInteropTest](2026-11-28-native-sync-GoInteropTest.xml) | 1 |
| [JamRpcClientTest](2026-11-28-native-sync-JamRpcClientTest.xml) | 9 |
| [RoomReplicaTest](2026-11-28-native-sync-RoomReplicaTest.xml) | 7 |
| [RoomSessionClockTest](2026-11-28-native-sync-RoomSessionClockTest.xml) | 2 |
| [RoomSessionTest](2026-11-28-native-sync-RoomSessionTest.xml) | 17 |
| [RoomPlaybackControllerTest](2026-11-28-native-sync-RoomPlaybackControllerTest.xml) | 12 |
| [WaveAudioTest](2026-11-28-native-sync-WaveAudioTest.xml) | 5 |

[Go tests](2026-11-28-native-sync-go-tests.txt), [Go race tests](2026-11-28-native-sync-go-race.txt), [vet (exit zero; no output)](2026-11-28-native-sync-go-vet.txt). Buf lint/breaking passed; forced regeneration reproduced all eight [Go files](2026-11-28-native-sync-go-generation.json) and all ten [Kotlin/Java-lite files](2026-11-28-native-sync-kotlin-generation.json) exactly. [Upstream CI metadata](2026-11-28-native-sync-upstream-ci.json) applies to upstream main only.

## What the tests establish

The clock tests cover symmetric estimates, asymmetric-delay bias within the RTT bound, selection of the faster half of a bounded window, unique probe/reset/expiry behavior, matching/duplicate rejection, invalid timestamp order, overflow, backward time, aging and extra uncertainty for older player observations. Session tests verify that replies are consumed before UI StateFlow conflation, calibration waits for recovery, resampling uses new IDs, managed probes cannot be bypassed, and estimates expire even when heartbeats keep the transport alive.

The controller tests use a fake provider and controlled elapsed time. They check readiness after preparation and five fresh samples, future scheduling, a scheduled-to-playing transition without double preparation/start, late snapshot catchup from the correct base/reference, canceled slow preparation, paused generation canceling an armed start, background/foreground resampling, disconnect handling, stale clock pause/catchup, unsupported providers/durations/capabilities, preparation failure, signal admission failure, timestamped versus stale frames, correction version/age/cooldown fences, and room-end/close cleanup. The provider is not Media3 in these tests.

The actual Kotlin-to-Go test starts the authenticated Go room service over loopback TLS, obtains five real clock exchanges, confirms a permission mutation and queue addition/selection, signals readiness, observes scheduled/playing state, sends a report at its elapsed observation instant, and verifies the assessment echoes the playback version and observation timestamp with zero modeled drift. It does not play or record audio. Software RTT/offset assertions are protocol checks, not an audio or performance benchmark.

A newly added Go interoperability helper initially failed Kotlin compilation because it accessed a nullable command outcome unsafely. It was corrected before the successful final runs.

## Backend/protocol evidence

With the owned PostgreSQL 17.11 instance running over its private Unix socket and both database test environment variables set:

```sh
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./... ./internal/transport/testdata/androidfixture
```

All passed using Go 1.27.4 (`X:nodwarf5`) and writable caches in `/tmp`. PostgreSQL was stopped after validation. No external database was changed. The drift transport test now verifies the echoed playback version and observation timestamp as well as observation-time drift comparison. Existing helper subprocesses built without `-race` are not themselves race-instrumented.

Buf lint and breaking checks against local HEAD passed. Added drift-assessment fields are additive; existing field numbers and enum values remain intact. Exact regenerated-source comparisons are linked below.

## Remote CI scope

The upstream `main` is still `04af2f02595cdef076e284f04026164a442701fd`. Its existing [Go foundation workflow](https://github.com/woeter69/jamkit/actions/runs/46136673406) completed successfully, as confirmed through the GitHub Actions API. This verifies that upstream revision only. The current expanded local changes/workflows have not run on GitHub.

## Remaining gates

- Connect room/TLS/identity UI and ViewModel ownership to the new binding. Add Android TLS-provider initialization and the required networking permission as part of that actual flow.
- Wire real lifecycle callbacks, audio-focus/noisy-route recovery and network changes, then validate them on supported Android hardware or an accelerated runner.
- Validate Media3 decoding/playback, physical output timing, drift, interruptions, seek behavior, sustained battery/performance behavior and audible alignment. Current counters record software operations, not heard corrections.
- Verify actual suspend handling on both server and devices. The 16-exchange window, two-second probe timeout, ten-second sample lifetime, 200 ppm aging, 50 ms quality gate and correction time limits are experimental policy, requiring device evidence.
- The previous software-emulator startup/instrumentation failures remain open. The user has no device or accelerated runner available. This stage did not rerun connected tests or remove that blocker.
- Apple clients, MusicKit verification/licensing and production readiness remain unfinished. Apple Music is not enabled by this code.

Subsequent stage: the [room UI validation record](2026-11-28-room-ui.md) supersedes the first remaining gate above for the debug development path. Native runtime and production sign-in gates remain.
