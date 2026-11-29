# Swift managed-clock validation — 2026-11-29

## Change

Swift now has a bounded elapsed-clock estimator and managed probe sampling inside the room session actor. It calibrates after recovery, samples periodically, ages uncertainty and invalidates timing on resampling, reconnect, failure, closure or room end. Views can skip state updates without losing exchanges. [ADR 0029](../adr/0029-swift-clock-sampling.md) records the decision and assumptions.

Session clock reads now also check monotonic progress between observations, including watchdog polls and command submission. Submission validates its timestamp before enqueueing; an invalid reading cannot send a mutation without registering its pending outcome. Attempt cleanup is installed before clock initialization can fail.

## Results

| Check | Result |
| --- | --- |
| Complete Swift XCTest suite, two final runs | **72 passed each**, zero failures/errors/skips |
| Linux release `JamkitNetwork` library target | Passed |
| Handwritten Swift strict format lint | Passed |
| Worktree whitespace check | Passed |
| Generated Swift source comparison | All twelve match the previous stage's reproduced generation hashes |

The suite retains all fifty previous tests and adds eleven core estimator tests, ten managed session tests and one real Go TLS calibration/resampling test. The new tests are picked up by the existing Swift CI glob; this workflow has not run remotely. No Android or Go production source or shared wire schema changed in this stage, and no new Android build or full Go/PostgreSQL/race run is claimed. Prior records remain [Swift session](2026-11-29-swift-session.md) and [Swift transport](2026-11-29-swift-transport.md).

The final tests used the signed Swift 6.4.2 Linux toolchain, local compatibility libraries and explicit native build backend documented in those records. Logs contain the known native-backend deprecation warning. The test script rebuilt and exported the binary Go fixture, ephemeral Go TLS service and actual standalone server/development-credential utility. Their tests executed with no skips. Dependencies and generated contracts remain pinned.

Commands included (with the documented loader/cache environment):

```sh
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-clock-first.xml"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-clock-repeat.xml"
swift build --build-system native --cache-path "$PWD/.tooling/swift-cache" --config-path "$PWD/.tooling/swift-config" --security-path "$PWD/.tooling/swift-security" --package-path apple --configuration release --target JamkitNetwork --jobs 2
swift format lint --strict --configuration apple/.swift-format apple/Package.swift apple/Sources/JamkitCore/*.swift apple/Sources/JamkitNetwork/*.swift apple/Tests/JamkitCoreTests/*.swift apple/Tests/JamkitNetworkTests/*.swift
git diff --check
```

## Coverage and limits

Core tests verify known offsets/RTT, server processing and asymmetric delay, faster-half selection, sixteen-sample bounds, identity/ID/send-time matching, duplicates, reset and late replies, two-second pending timeout, malformed matched replies, timestamp order, backwards time, exact ten-second expiry, observation aging, jitter, extreme signed arithmetic and checked conversions. Negative server/local elapsed exchange timestamps are invalid. Cached estimates require a fresh-at-use check; a computed estimate does not refresh the age of its underlying samples.

Session tests verify initial five-exchange sampling independently of update collection, bounded conflated subscriptions, epoch stamping, unknown/duplicate replies, resampling with increasing IDs, periodic sampling, pending replacement, expiry without further incoming events, reconnect reset, closure cleanup, malformed matched replies, output queue pressure and disabled sampling. They also verify backwards time between polls even when still later than the newest incoming event, and that a backwards timestamp cannot enqueue an untracked mutation. A clock estimate can be present with fewer than five exchanges; control Ready remains independent of timing quality.

The new real Go test creates a room over TLS, runs a Swift actor session, collects at least five matched exchanges, checks a coherent estimate and checked round-trip time conversion, invalidates timing, collects five fresh exchanges and ends the room. Session/client tasks are joined and memory credentials cleared. The existing lost-vote-confirmation test also runs with default managed sampling, preserving uncertainty and no replay.

These tests measure neither clock accuracy nor audio output. RTT includes application/stream queueing; asymmetric paths can bias midpoint offset. The two-second timeout, ten-second lifetime, five-sample requirement and 200 ppm aging allowance remain software assumptions. The real Go test does not assert a performance threshold or exact sample count at an arbitrary scheduler instant.

## Evidence

- [First test log](2026-11-29-swift-clock-tests-first.txt), [repeat log](2026-11-29-swift-clock-tests-repeat.txt), [first XML](2026-11-29-swift-clock-tests-first.xml), [repeat XML](2026-11-29-swift-clock-tests-repeat.xml), and [per-class totals](2026-11-29-swift-clock-checks.json).
- [Release build](2026-11-29-swift-clock-release.txt), [strict formatting](2026-11-29-swift-clock-format.txt), [whitespace output](2026-11-29-swift-clock-diff-check.txt), [source hashes](2026-11-29-swift-clock-sources.json) and [Linux module hashes](2026-11-29-swift-clock-artifacts.json). Successful lint/whitespace outputs are empty.
- [Prior generated-source reproduction](2026-11-29-swift-session-generated.json); all twelve current generated files were compared with its `after_sha256` hashes. The generator was not rerun in this stage.

GitHub `main` was checked again and remains `04af2f02595cdef076e284f04026164a442701fd`, matching the local base. Work is uncommitted and unpublished.

## Remaining work

Provider scheduling, readiness/clock quality binding, observation-time drift handling, original local audio playback, native Apple lifecycle/route adapters, Transport Services, SwiftUI, Keychain/sign-in and Apple SDK/device validation remain unfinished. A future provider and session must share an injected local elapsed clock origin. Default session timing cannot be directly compared to a separately chosen local origin. Native sleep/network handover behavior and audible alignment remain unverified. No device/emulator run was attempted; the user has no Android device or accelerated runner. MusicKit remains disabled behind the existing policy and capability gate.
