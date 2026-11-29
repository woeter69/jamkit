# Apple original demo-audio stage — 2026-11-29

## Implementation and current verification

The Swift core now includes Android's three original demo selections and bounded 22,050 Hz signed 16-bit synthesis. The new `JamkitAudio` library supplies a main-actor AVAudioEngine/file-segment provider, private temporary-file ownership, cancellable/joined preparation, best-effort elapsed/host-clock scheduling, seek/pause/end semantics and render-time observations. [ADR 0031](../adr/0031-apple-demo-audio-provider.md) defines the contract and experimental timing guards.

Local Linux checks: **106 XCTest cases passed**, zero failures/errors/skips. Eight new portable cases check catalog parity, search, full PCM lengths/amplitude/fades, independent formula sample points, invalid bounds, cancellation and elapsed/frame arithmetic. Strict Swift format checks passed. [Test log](2026-11-29-apple-audio-linux-tests.txt), [XML](2026-11-29-apple-audio-linux-tests.xml) and [format output](2026-11-29-apple-audio-format.txt) retain that evidence. The local signed Swift 6.4.2 toolchain and native-backend compatibility setup are unchanged from earlier records.

The AVFAudio implementation and its seventeen tests are guarded out on Linux. Their source checks provider preparation/replacement/cancellation/closure with a controlled driver, render timestamp validation, elapsed/host divergence, missing frames, native offline PCM, future scheduling, stop before a deadline, startup catchup, completion fencing and private-file cleanup. These are planned coverage until the macOS job actually runs them; the portable pass does not validate those APIs.

The Apple workflow now also builds the audio release library and cross-compiles network/audio libraries for `arm64-apple-ios18.0-simulator` using the selected Xcode SDK. That is a library build gate, not an iOS app build or simulator execution. **Expanded macOS/offline-render and iOS cross-compilation results are pending.** The previous [Apple SDK record](2026-11-29-github-ci.md) covers the earlier 98-test foundation, before this adapter existed.

No SwiftUI app, native system route/interruption/lifecycle registration, background media integration, physical audio output or audible alignment result is established by this stage. No device is available for those checks. MusicKit remains disabled; all generated audio is original local demo content.
