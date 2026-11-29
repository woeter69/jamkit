# Swift demo playback binding validation — 2026-11-29

## Change

A portable main-actor `RoomPlaybackController` now connects the actor-owned control session to an injected `AudioProvider`. It serializes preparation with cancellation/joining, checks timing quality before readiness and output, converts schedules, catches up recovered snapshots, fences lifecycle/network resampling and consumes timestamped drift feedback. `ElapsedClock` supplies a shared injectable origin and `PlaybackTimeline` preserves resumed positions. [ADR 0030](../adr/0030-swift-demo-playback-binding.md) records contracts and software assumptions.

Integration review corrected an observation-order bug: reading local time before taking the provider snapshot made a newly captured observation look future-dated. The controller now reads time afterward and rechecks timing quality. A deterministic advancing-clock regression and the actual Go TLS flow cover the correction. Explicit clock/session identities also fence readiness/drift before session stamping, preventing old provider work from being restamped into a replacement epoch.

## Checks

| Check | Result |
| --- | --- |
| Complete final Swift XCTest suite | **98 passed each in two final runs**, zero failures/errors/skips |
| Linux release `JamkitNetwork` library target | Passed |
| Handwritten Swift strict format lint | Passed |
| Worktree whitespace check | Passed |
| Generated Swift source comparison | All twelve match the previous reproduced generation hashes |

Both final runs include the signal-identity guard, atomic reset-revision barrier, rejected-reset recovery and clock validity through scheduled deadlines. The linked artifacts refer to that code. New tests are covered by the existing Swift CI globs; no remote workflow run is claimed.

The suite uses the signed Swift 6.4.2 Linux toolchain, existing local compatibility libraries and explicit native build backend documented in the [session record](2026-11-29-swift-session.md). The native backend emits its known deprecation warning. The test script builds and exports the binary Go fixture, ephemeral Go TLS service and actual standalone server/development credential utility. Go is `go1.27.4-X:nodwarf5 linux/amd64` on this host. Dependencies remain pinned. No shared wire schema, Go production code or Android code changed in this stage. Separate pre-push Go/race/vet and protocol checks are recorded in the [publication record](2026-11-29-publish.md); database tests were skipped in those fresh runs. No fresh Android build is claimed.

Commands (from the repository root):

```sh
export PATH="$PWD/.tooling/swift-6.4.2/usr/bin:$PATH"
export LD_LIBRARY_PATH="$PWD/.tooling/swift-compat/usr/lib/x86_64-linux-gnu"
export JAMKIT_SWIFT_BUILD_SYSTEM=native
export CLANG_MODULE_CACHE_PATH="$PWD/.tooling/swift-module-cache"
export SWIFTPM_MODULECACHE_OVERRIDE="$PWD/.tooling/swift-module-cache"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-playback-first.xml"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-playback-repeat.xml"
swift build --build-system native --cache-path "$PWD/.tooling/swift-cache" --config-path "$PWD/.tooling/swift-config" --security-path "$PWD/.tooling/swift-security" --package-path apple --configuration release --target JamkitNetwork --jobs 2
swift format lint --strict --configuration apple/.swift-format apple/Package.swift apple/Sources/JamkitCore/*.swift apple/Sources/JamkitNetwork/*.swift apple/Tests/JamkitCoreTests/*.swift apple/Tests/JamkitNetworkTests/*.swift
git diff --check
```

## Coverage and limits

The 26 additional tests comprise four elapsed-clock/timeline cases, twenty-one controller cases and one real Go TLS/software-provider case. They cover resumed bases, scheduling boundaries, duration clamping, invalid bounds, preparation/readiness/quality ordering, a schedule arriving during preparation, generation cancellation without overlapping preparation, pause cancellation of armed output, reconnect catchup, clock expiry and rearming, suspended and delayed-publication resampling barriers, rejected overlapping resets, explicit local retry, future-deadline clock validity, background/foreground, unsupported provider/duration/capabilities, preparation failure/timeout, outgoing queue failure, backwards time, completion, implausible future deadlines, bounded conflated observers, stream termination and joined closure. Drift checks cover observation age, observations captured during snapshot reads, version matching and correction cooldown. Existing session tests now also check mismatched explicit clock/session signal rejection.

The real Go test creates a room over TLS, runs a Swift session and software provider with the same elapsed clock, calibrates, issues Play, receives a server schedule after controller readiness, observes Playing and a real server drift assessment, invalidates timing, recalibrates and rearms, then pauses and ends the room. Controller, session and client tasks are joined and memory credentials cleared. No exact dispatch or RTT threshold is asserted.

The software provider returns calculated positions and records requested deadlines; it renders no audio. Polling and deadlines are best effort. The fifty-millisecond uncertainty gate, five-sample minimum, observation freshness limits, correction cooldown and preparation timeout remain software policies. Preparation must cooperate with cancellation; structured tasks cannot forcibly terminate a noncooperating provider. Lifecycle methods are explicit hooks, with no native system registrations. This is neither an Apple SDK build nor a clock/output accuracy measurement, capacity benchmark, or audible alignment result.

## Evidence

- [First run](2026-11-29-swift-playback-tests-first.txt), [repeat run](2026-11-29-swift-playback-tests-repeat.txt), [first XML](2026-11-29-swift-playback-tests-first.xml), [repeat XML](2026-11-29-swift-playback-tests-repeat.xml), [final test log](2026-11-29-swift-playback-tests.txt), [XML](2026-11-29-swift-playback-tests.xml) and [per-class counts](2026-11-29-swift-playback-checks.json).
- [Linux release build](2026-11-29-swift-playback-release.txt), [strict formatting](2026-11-29-swift-playback-format.txt) and [whitespace check](2026-11-29-swift-playback-diff-check.txt). Successful lint/whitespace outputs are empty.
- [Source hashes](2026-11-29-swift-playback-sources.json), [Linux module hashes](2026-11-29-swift-playback-artifacts.json) and [generated-source comparison](2026-11-29-swift-playback-generated.json). Generation was not rerun; the comparison uses the prior stage's reproduced hashes. Release modules were produced after the final source edits.

These checks preceded the requested commit/push. No device/emulator run or Apple SDK build was attempted.

## Remaining work

Implement a native demo-audio adapter on an Apple SDK host and verify its cancellation, deadlines, output observations and exclusive ownership. Native Apple networking, lifecycle/route/interruption adapters, SwiftUI, Keychain/sign-in and device measurements remain open. MusicKit remains disabled behind the existing [policy and capability gate](../musickit-limitations.md). This stage does not establish distributed Apple Music playback permission.
