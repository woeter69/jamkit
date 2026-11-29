# Swift room-session validation — 2026-11-29

## Change

Swift now has an actor-owned room control session using the existing TLS transport and ordered replica. It owns one attempt at a time, bounded outgoing/state buffers, recovery completion, command confirmations/floors, uncertainty, deadlines, heartbeat, automatic retry budgets and explicit retry after transient exhaustion. Close/cancellation joins attempt work and finishes subscriptions. [ADR 0028](../adr/0028-swift-room-session.md) defines ownership and limits.

Review exposed two confirmation defects shared with Kotlin: a second matching acknowledgement could lower an already known floor during catchup, and a matching rejection could replace that known acceptance. Both clients now reject those contradictions while preserving the accepted outcome/floor. The two new regression tests in each language failed before the fixes and passed afterward.

## Results

| Check | Result |
| --- | --- |
| Complete Swift suite, two final runs | **50 passed each**, zero failures/errors/skips |
| Linux release `JamkitNetwork` library target | Passed |
| Complete Android JVM/host suite | **145 passed**: 64 network, 81 app; zero failures/errors/skips |
| Android packaging | Debug APK, instrumentation test APK and minified unsigned release APK passed |
| Android lint | Zero errors, fourteen warnings |
| Handwritten Swift format, shell syntax and whitespace | Passed |
| Swift generation check | All twelve generated files reproduced byte for byte |

Swift uses the same signed Swift 6.4.2 Linux toolchain and explicit native build-backend workaround recorded in the [foundation](2026-11-29-swift-foundation.md) and [transport](2026-11-29-swift-transport.md) records. The final Swift logs contain the known backend deprecation warning. Android uses the existing pinned JDK/SDK/Gradle setup, with test tasks explicitly cleaned and `JAMKIT_GO_FIXTURE` set to the rebuilt shared Go fixture. The Swift test script built/exported all Go fixture and standalone-server paths, so those cases ran rather than skipping.

No Go production source, shared schema or generated contract changed in this stage. The preceding [transport record](2026-11-29-swift-transport.md) contains the latest complete Go/PostgreSQL/race/vet run. This stage's Swift suite includes real Go TLS and the actual standalone-server/credential checks in addition to the new session test.

Commands included:

```sh
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-session-first.xml"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-session-repeat.xml"
swift build --build-system native --package-path apple --configuration release --target JamkitNetwork --jobs 2
android/gradlew -p android :network:cleanTest :app:cleanTestDebugUnitTest :network:test :app:testDebugUnitTest --no-daemon --console=plain
android/gradlew -p android :app:assembleDebug :app:assembleDebugAndroidTest :app:assembleRelease :app:lintDebug --no-daemon --console=plain
./scripts/generate-swift-proto.sh
```

Local Swift commands supplied the workspace caches/configuration/security paths and compatibility-library loader path. Formatting covered all handwritten Swift, shell syntax covered the scripts, and whitespace checks covered the worktree. The CI configuration remains local; no remote CI or Apple SDK build is claimed.

## Coverage

The Swift session tests cover recovery before commands, single-use ownership, close before run, cancellation while parked, rejection/status propagation, one pending mutation, matching acknowledgement plus shared catchup, retained floors across disconnect, uncertainty review, bounded outgoing pressure and heartbeat failure, separate recovery/silence/command deadlines, backward elapsed time, terminal statuses, non-resetting automatic retry budgets, stale callback rejection, eight bounded latest-state observers, payload size after epoch stamping, and retry-delay extremes without integer overflow. A session-owned protocol failure can trigger bounded fresh recovery even if a transport wraps its original error; unrelated transport integrity errors retain their terminal classification.

The confirmation regressions cover both cursor and version regression while catchup is pending, plus a rejection contradicting known acceptance. Existing normal rejection and successful catchup tests still pass. Kotlin uses unsigned comparisons for the new checks, consistent with the existing wire representation.

### Real Go session recovery

Two Swift session actors use separate authenticated clients against the real ephemeral Go TLS service. The host adds a real queue item and waits for confirmation. The guest votes; a client-side wrapper drops the real private acknowledgement and marks its next connection attempts offline. The host observes exactly one vote.

With the test retry budget set to zero, the guest parks with an Uncertain outcome and the original request ID. Waiting starts no new attempt. One explicit round fails offline; a second succeeds after restoring the wrapper. Full recovery retains uncertainty and the queue's one vote. Exactly one guest vote was passed to the RPC writer across these attempts. New mutation submission remains blocked until explicit review. The host then ends the real room, both sessions observe Ended, and their runners/clients are joined and credentials cleared. Host mutation tests wait for the guest's observed version floor to avoid racing presence updates.

This is software stream fault injection, not physical packet loss, mobile process survival, device suspend or audio output validation. The session does not infer acceptance from a matching recovered queue.

## Evidence

- [Swift first log](2026-11-29-swift-session-tests-first.txt), [repeat log](2026-11-29-swift-session-tests-repeat.txt), [first XML](2026-11-29-swift-session-tests-first.xml), [repeat XML](2026-11-29-swift-session-tests-repeat.xml), and [release build](2026-11-29-swift-session-release.txt).
- [Failing Swift confirmation regressions before the fix](2026-11-29-swift-session-regression-before.txt), [failing Kotlin regressions](2026-11-29-kotlin-confirmation-regression-before.txt), and [passing Kotlin regressions](2026-11-29-kotlin-confirmation-regression-after.txt). The final full Swift reports cover the corrected cases.
- [Android test log](2026-11-29-swift-session-android-tests.txt), [per-class inventory](2026-11-29-swift-session-android-checks.json) and [packaging/lint log](2026-11-29-swift-session-android-build.txt).
- [Format lint](2026-11-29-swift-session-format.txt), [generation log](2026-11-29-swift-session-generation.txt), [generation comparison](2026-11-29-swift-session-generated.json), [whitespace output](2026-11-29-swift-session-diff-check.txt), [source hashes](2026-11-29-swift-session-sources.json) and [artifact hashes](2026-11-29-swift-session-artifacts.json). Successful lint/whitespace outputs are empty. Local artifacts are Linux Swift modules and Android APKs; the release APK is unsigned.

GitHub `main` was checked at the start and remains at the previously recorded `04af2f02595cdef076e284f04026164a442701fd` for that check. Work is uncommitted/unpublished. Official Swift cancellation, buffering and ContinuousClock APIs were inspected; physical behavior remains a separate gate.

## Remaining work

Swift matched probes, aged clock estimates, output scheduling/drift feedback, native provider/lifecycle integration, Transport Services, SwiftUI, Keychain/sign-in and Apple SDK/device validation remain unfinished. Ready in this session means room recovery completed. It does not prove timing accuracy or provider capability. `latestPrivateEvent` is a conflated diagnostic value; timing logic must process samples in the receive path. Room/outcome state is in memory and does not survive process death or a new session actor. MusicKit remains gated. No device/emulator run was attempted; the user has no Android device or accelerated runner available.
