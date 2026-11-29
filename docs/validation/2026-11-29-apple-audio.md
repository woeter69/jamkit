# Apple original demo-audio stage — 2026-11-29

## Implementation and current verification

The Swift core now includes Android's three original demo selections and bounded 22,050 Hz signed 16-bit synthesis. The new `JamkitAudio` library supplies a main-actor AVAudioEngine/file-segment provider, private temporary-file ownership, cancellable/joined preparation, best-effort elapsed/host-clock scheduling, seek/pause/end semantics and render-time observations. [ADR 0031](../adr/0031-apple-demo-audio-provider.md) defines the contract and experimental timing guards.

Local Linux checks: **106 XCTest cases passed**, zero failures/errors/skips. Eight new portable cases check catalog parity, search, full PCM lengths/amplitude/fades, independent formula sample points, invalid bounds, cancellation and elapsed/frame arithmetic. Strict Swift format checks passed. [Test log](2026-11-29-apple-audio-linux-tests.txt), [XML](2026-11-29-apple-audio-linux-tests.xml) and [format output](2026-11-29-apple-audio-format.txt) retain that evidence. The local signed Swift 6.4.2 toolchain and native-backend compatibility setup are unchanged from earlier records.

## Native validation and corrections

The AVFAudio implementation and seventeen tests are guarded out on Linux. At `954b94d`, **all seventeen native audio tests passed on macOS**, including the real AVAudioEngine offline provider integration; the selected integration case also passed under XCTest/LLDB. [Full report](2026-11-29-apple-audio-timestamp-fix-tests.xml), [test log](2026-11-29-apple-audio-timestamp-fix-tests.txt) and [native recheck](2026-11-29-apple-audio-timestamp-fix-native-recheck.txt) retain that evidence. The overall 123-case suite still had one unrelated deadline-test failure, so that run is not a passing full-suite result.

The native tests cover silent preparation/replacement/cancellation/closure, render timestamp validation, elapsed/host divergence, missing frames, original offline PCM, future scheduling, stop before a deadline, startup catchup, completion fencing and private-file cleanup. The first public-provider integration run exposed an actual adapter bug: `lastRenderTime` can be non-nil while neither its sample nor host timestamp is valid. Passing it to `playerTime(forNodeTime:)` triggered an AVAudioPlayerNode assertion. The adapter now checks those validity flags before conversion. The [initial failed XML](2026-11-29-apple-audio-macos-failed-tests.xml) and [native diagnostic](2026-11-29-apple-audio-native-crash.txt) preserve the failure, including the misleading task-allocator abort message.

The initial `f798edb` run compiled both macOS release libraries and both iOS simulator libraries. At `954b94d`, Linux CI again passed 106 cases without failures/errors/skips, and both iOS libraries cross-compiled for `arm64-apple-ios18.0-simulator`. These are library checks, not an iOS application build or simulator execution. [CI metadata and report hashes](2026-11-29-apple-audio-github.json) retain exact revisions, run/artifact identities and result scopes. The earlier [Apple SDK record](2026-11-29-github-ci.md) covers the 98-test foundation before this adapter existed.

The remaining deadline regression expected only DeadlineExceeded, but a server HTTP/2 cancellation can race the local timer. The [pinned NIO transport source](https://github.com/grpc/grpc-swift-nio-transport/blob/0895a88fdaaa549548ebab9c6a0571d5d499df5d/Sources/GRPCNIOTransportCore/GRPCStreamStateMachine.swift) maps a reset to Unavailable. The revised test first warms the connection through a server-rejected empty-name request, then requires the delayed identity call to fail after at least 90 ms and before three seconds. It accepts DeadlineExceeded or only the exact `0x8: cancel` reset message; other Unavailable errors fail. The ten-millisecond lower tolerance is a software-test allowance, not an RPC precision claim. Production transport behavior is unchanged.

## Final verified CI

All run dates below are UTC (the final local date was 2026-11-30). The final Apple workflow passed at `5fea0a1`; the Linux workflow passed at `d4f19a8`. Their library/test sources are identical: `5fea0a1` adds only the early Apple report-validator check.

| Check | Inspected result | Evidence |
| --- | --- | --- |
| Linux Swift CI | 106 cases; zero failures/errors/skips; AVFAudio excluded | [Run 46295221717](https://github.com/woeter69/jamkit/actions/runs/46295221717), [XML](2026-11-29-apple-audio-linux-ci-tests.xml) |
| macOS Swift CI | 123 cases; zero failures/errors/skips; includes 17 native audio cases | [Run 46295256668](https://github.com/woeter69/jamkit/actions/runs/46295256668), [XML](2026-11-29-apple-audio-macos-ci-tests.xml), [log](2026-11-29-apple-audio-macos-ci-tests.txt) |
| macOS release libraries | JamkitNetwork and JamkitAudio both completed | [Network](2026-11-29-apple-audio-macos-ci-release.txt), [audio](2026-11-29-apple-audio-macos-ci-audio-release.txt) |
| iOS simulator library cross-compilation | Both targets completed for arm64/iOS 18 | [Network](2026-11-29-apple-audio-ios-ci-network.txt), [audio](2026-11-29-apple-audio-ios-ci-audio.txt) |

The [Apple toolchain report](2026-11-29-apple-audio-macos-ci-toolchain.txt) confirms Darwin arm64, Xcode 26.3 build 17C529, Apple Swift 6.2.4, arm64 macOS 15 target, macOS/iOS simulator SDK 26.2 and Go 1.26.0. [Source hashes](2026-11-29-apple-audio-sources.json) and [run/artifact/report metadata](2026-11-29-apple-audio-github.json) identify exact inputs and retained outputs. Ten local repetitions of the revised deadline case also passed; these are functional regressions, not a latency benchmark.

The first full 123-case pass at `eb5cad9` exposed a portability error in the validator itself: FoundationXML is a separate module on Linux, while Apple supplies XMLParser through Foundation. The conditional import and an early Apple-toolchain gate now pass in the final workflow. Earlier green CI badges and failed intermediate runs are retained as historical evidence, not counted as final passes.

No SwiftUI app, native system route/interruption/lifecycle registration, background media integration, physical audio output or audible alignment result is established by this stage. No device is available for those checks. MusicKit remains disabled; all generated audio is original local demo content.

## Test-result gate

`test-swift.sh` now removes the old selected report before building fixtures, writes a fresh XML report, and independently validates it even if SwiftPM returns success. CI also requires at least 106 Linux/123 macOS cases, with no failures, errors or skips. Local fixture checks accepted a valid report and rejected failure/error/skip/empty/truncated reports; wrapper checks rejected failed or missing fresh reports despite a simulated successful test command. Linux FoundationXML accepted a truncated XML document, so the validator explicitly requires a closed root element. These tooling checks do not exercise AVFAudio.
