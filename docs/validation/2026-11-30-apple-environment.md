# Apple playback environment stage — 2026-11-30

## Implementation and verification boundary

The portable playback controller now has synchronous output holds and fenced asynchronous release. `RoomPlaybackEnvironment` owns foreground/network/audio state and one coalesced reset worker. `JamkitApple` composes native application, audio and default-network inputs. [ADR 0032](../adr/0032-apple-playback-environment.md) defines ownership, callback handoff, resume policy and replacement of native objects after engine/media-server reset.

Local Linux checks: **116 XCTest cases passed**, zero failures/errors/skips, including ten new environment regressions. They cover initial-path/five-sample gating, cancellation before returning, explicit local resume, missing legacy interruption end, bounded bursts, superseded resets, foreground preparation cancellation/join, close during reset, service restart and UInt64 clock-revision exhaustion. [Log](2026-11-30-apple-environment-linux-tests.txt), [XML](2026-11-30-apple-environment-linux-tests.xml) and [strict format output](2026-11-30-apple-environment-format.txt) retain the results. The signed Swift 6.4.2/native-backend Linux compatibility setup is unchanged from the previous stage.

The Apple-only implementation is excluded on Linux. Thirteen new native tests check actual NotificationCenter object scoping, bounded asynchronous batches, sticky transitions, callback cleanup, posting without blocking on MainActor, notification-driven cancellation of a real offline start, workspace sleep/wake, lost/restored path conflation, public provider identity and ownership, and one passive NWPathMonitor callback. All thirteen ran successfully in the first Apple workflow: the retained [146-case XML](2026-11-30-apple-environment-first-macos-tests.xml) has zero failures/errors/skips. The expanded Apple workflow requires at least 146 cases and adds JamkitApple release and arm64 iOS 18 simulator library builds. The first run also completed all three macOS release and iOS library targets at `61ec6c1`; [metadata](2026-11-30-apple-environment-github.json) retains its exact scope. The final corrected implementation also passed all expanded gates at `b2f8fb8`, including explicit post-reset resume intent and unscoped process-wide session notifications. The earlier [audio stage](2026-11-29-apple-audio.md) remains the verified 123-case native baseline.

Source inputs are retained in the [hash manifest](2026-11-30-apple-environment-sources.json). No backend schema, Android source, production authentication or MusicKit implementation changes are introduced.

## Final CI verification

Both final workflows passed at `b2f8fb84b500c4c98fea862ad3b148238f34b8e9`:

| Check | Inspected result | Evidence |
| --- | --- | --- |
| Linux Swift CI | 116 cases; zero failures/errors/skips; Apple-only code excluded | [Run 46350676415](https://github.com/woeter69/jamkit/actions/runs/46350676415), [XML](2026-11-30-apple-environment-linux-ci-tests.xml) |
| macOS Swift CI | 146 cases; zero failures/errors/skips; all 13 new native cases ran | [Run 46350676433](https://github.com/woeter69/jamkit/actions/runs/46350676433), [XML](2026-11-30-apple-environment-macos-ci-tests.xml), [log](2026-11-30-apple-environment-macos-ci-tests.txt) |
| macOS release targets | JamkitNetwork, JamkitAudio and JamkitApple completed | [Network](2026-11-30-apple-environment-macos-ci-release.txt), [audio](2026-11-30-apple-environment-macos-ci-audio-release.txt), [environment](2026-11-30-apple-environment-macos-ci-environment-release.txt) |
| iOS simulator library targets | All three completed for arm64/iOS 18 | [Network](2026-11-30-apple-environment-ios-ci-network.txt), [audio](2026-11-30-apple-environment-ios-ci-audio.txt), [environment](2026-11-30-apple-environment-ios-ci-environment.txt) |

The retained [toolchain report](2026-11-30-apple-environment-macos-ci-toolchain.txt) confirms Darwin arm64, Xcode 26.3 build 17C529, Apple Swift 6.2.4, macOS 15 target, SDK 26.2 and Go 1.26.0. [Run/artifact metadata](2026-11-30-apple-environment-github.json) records exact hashes and scopes. No sample-rate, callback-latency or audible-alignment benchmark is implied.

## Remaining application/device gates

There is still no SwiftUI application owner, audio-reopen UI, background media integration or physical device result. The libraries register native callbacks when explicitly started, but synthetic notifications do not prove physical route changes, suspend/wake timing, actual interruptions, network transitions or audible alignment. iOS cross-compilation alone does not run UIKit/audio-session handlers. MusicKit remains disabled and all audio remains original local content.
