# Explicit room recovery after retry exhaustion — 2026-11-29

This stage began November 28 and finished after midnight November 29 in Asia/Kolkata. Raw test XML uses UTC timestamps. Local HEAD and GitHub main matched `04af2f02595cdef076e284f04026164a442701fd` at the start; the expanded changes remain local.

## Scope

The client now parks an exhausted transient room connection instead of destroying the runner and its recovery knowledge. An explicit Reconnect action starts another bounded round on the same session. Native Jam and Listen surfaces expose the action and route uncertain/fatal states to review. See [ADR 0023](../adr/0023-explicit-recovery-after-retry-exhaustion.md).

Authentication, permission, unavailable-room and exhausted integrity/protocol failures remain terminal. Credentials are not refreshed or replaced by retry. The server can expire/end the room while the client is disconnected. This stage implements same-process client recovery; it does not promise Android process survival or recovery from an expired identity.

## Session invariants checked

- Failed stream, heartbeat/watchdog and outgoing queue end before `WaitingForRetry`. Advancing virtual time while parked starts no RPC. Route/clock resampling does not wake it.
- Each explicit admission starts one bounded round. Duplicate admissions are rejected while reconnecting. Successful/flapping streams do not reset the automatic allowance. Cumulative reconnects and explicit rounds remain distinct.
- Snapshot/cursor, uncertain outcome and confirmed-command floor survive parking. Retry sends a fresh Hello and recovery request, never old mutation payloads. New mutations remain blocked until Ready and explicit uncertainty acknowledgement.
- Known acknowledgements remain known; a snapshot predating their floor is rejected even after explicit retry. Authentication, permission and missing-room failures cannot be revived by retry. Closing interrupts parking and discards an already queued wake.
- The native binding, controller and route callback stay owned while parked. API 26/35 host checks exercise the native retry facade on the same session and verify final callback cleanup.

The previous automatic-exhaustion tests now explicitly close parked sessions rather than joining a terminal runner. The finite attempt counts, deadlines and output-queue assertions remain. No tests were skipped and no command uncertainty was cleared to obtain recovery.

## Real Go/TLS fault scenario

The two-participant coordinator integration still uses the real Go fixture, certificate verification and app JWTs. A client-side stream wrapper drops a real server command acknowledgement after the guest's vote, forces a transient failure, and refuses connection attempts while offline. The host sees the vote applied. The guest parks without another automatic attempt, explicitly tries one unsuccessful offline round, then explicitly reconnects after the wrapper is restored.

Recovery obtains a real snapshot and five fresh clock exchanges and returns to software playback. The lost command remains Uncertain with the same request ID. Exactly one vote mutation was sent, the queue has one vote, and no guest Play/Pause/Seek mutation was sent. Explicit review then admits new actions. The test continues through pause, host transfer, room end and credential cleanup.

This is application-stream fault injection. It does not drop physical packets, change a radio or measure sound. Its providers are silent software fakes.

## UI and rendering

Host Compose checks cover paused connection copy, explicit reconnect, active-attempt progress, disabled review before Ready, terminal authentication without a retry action, dark 1.3× text, and Listen-to-Jam reconnect/review navigation. Jam's new action uses native Material controls and 8 dp spacing. Ready still requires explicit review of an uncertain outcome. Progress is absent while parked.

Host phone captures were inspected for hierarchy and reachable reconnect/leave controls. These render explicit fixture states; they are not device screenshots. Impeccable native finish disposition remains **recapture**, since fresh emulator/device captures are unavailable. The user has no device or accelerated runner and the previous software-emulator ANRs remain unresolved.

## Final evidence

Two fresh full runs passed **143 tests each, zero failures/errors/skips**: 62 network tests and 81 app tests. Test outputs were explicitly cleaned before each run, and `JAMKIT_GO_FIXTURE` pointed to the current compiled fixture. The app total includes the preceding coverage plus coordinator admission, five new recovery UI interactions/layout cases, and two native facade cases (API 26 and 35).

Debug APK, instrumentation test APK, minified unsigned release APK and lint all passed in the final packaging run (1m 43s). Lint reported **zero errors and fourteen warnings**: twelve version notices, one backup extraction-rules notice and one obsolete launcher resource qualifier. No suppression was added. Connected instrumentation was not run.

The commands used JDK 21, Gradle 8.13, Android SDK 36/build-tools 35.0.0, Robolectric 4.18.1 and the pinned repository dependencies. Both full test runs cleaned their prior outputs; build/lint ran separately:

```sh
# Run twice, retaining the first XML results before cleaning again.
android/gradlew -p android :network:cleanTest :app:cleanTestDebugUnitTest \
  :network:test :app:testDebugUnitTest --no-daemon --console=plain
android/gradlew -p android :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

Evidence: [first test log](2026-11-29-retry-tests-first.txt), [repeat test log](2026-11-29-retry-tests-repeat.txt), [packaging/lint log](2026-11-29-retry-android-build.txt), [per-class XML inventory](2026-11-29-retry-checks.json), [APK hashes/sizes](2026-11-29-retry-artifacts.json), and [source hashes/sizes](2026-11-29-retry-sources.json). Host renders: [paused light phone](2026-11-29-retry-robolectric-reconnect-phone.png), [paused dark/large-text phone](2026-11-29-retry-robolectric-reconnect-dark-large-phone.png), and [recovered uncertainty](2026-11-29-retry-robolectric-recovered-uncertainty.png). These are fixture-state component renders with no device/system-bar evidence.

GitHub main was rechecked after the date rollover and remained at the same revision; the expanded local CI configuration was not executed remotely.

## Remaining gates

No connected instrumentation, physical long outage, process death/background recovery, native TLS/Media3 output or audible alignment result was obtained. Callback and binding host checks use Robolectric API 26/35 and a cancellable test stream, not those devices. Actual network handovers, process/credential lifecycle, server suspend handling, production sign-in, persistent credential protection, Apple clients, MusicKit capability/policy checks, performance measurements and production deployment/release validation remain open.

Backend source and wire schemas were unchanged. The earlier [room UI record](2026-11-28-room-ui.md) contains the latest full Go/PostgreSQL/race/vet run; the fresh checks here include real Kotlin-to-Go protocol interoperability and fault recovery. No remote CI run or release was published.
