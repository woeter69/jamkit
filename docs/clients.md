# Native client definition

## Shared provider contract

Each platform defines provider-neutral operations: search, resolve track, prepare, play, pause, seek, status, position, duration, capabilities, and observation stream. Capability flags identify scheduling, seeking, position resolution, and output controls. Network and sync logic depend on this contract, not MusicKit directly.

Demo providers use original synthesized or properly licensed local audio. Apple uses AVAudioEngine for controlled test audio; Android uses native media playback APIs and Media3 for supported controls and test audio. The Go simulator has a deterministic virtual provider. AppleMusicProvider uses only verified official APIs and is a separate adapter.

## Apple app

Swift, SwiftUI, Swift Concurrency and actors, gRPC Swift, SwiftProtobuf, MusicKit, Keychain, and XCTest. iOS navigation: Home, Browse, Search, Library, Jam; persistent mini-player opens full-screen Now Playing. macOS: sidebar, browsing area, persistent controls, collapsible queue/Jam pane. Native audio and synchronization run outside view state. SwiftUI must be compiled and tested on macOS with Xcode. The current [Swift foundation package](../apple/README.md) supplies generated contracts and portable recovery validation, declaring iOS 18/macOS 15 minimums for gRPC Swift 2. Linux checks do not validate those deployment targets or Apple framework behavior. The package now also has a scoped TLS 1.3 POSIX transport with Linux/Go interoperability checks. Its core/network libraries additionally pass native macOS SDK tests and a release build on the [GitHub Apple runner](validation/2026-11-29-github-ci.md); iOS application builds and UI checks are tracked in the local application stage below, while physical audio output remains unverified. An actor-owned Swift room session now manages bounded control recovery, command outcomes and matched elapsed-clock sampling. A main-actor demo playback controller now binds preparation, clock quality, readiness, best-effort deadlines and drift advice to an injected provider. The [original demo-audio stage](validation/2026-11-29-apple-audio.md) adds an AVAudioEngine provider with offline-render checks and iOS simulator library cross-compilation. The [native environment stage](validation/2026-11-30-apple-environment.md) now registers application/audio/default-network callbacks and fences recovery. The [local application stage](validation/2026-11-30-swiftui-app.md) adds SwiftUI navigation, an observable local player owner with explicit audio reopening, AppKit macOS window ownership ([ADR 0034](adr/0034-macos-window-ownership.md)), and iOS/macOS Xcode application schemes. At `63e8f73`, portable (129 cases), macOS SDK (159 cases), macOS/iOS release library builds, iPhone 18.5/26.2 and iPad 18.5 UI interaction suites (3/3 each), and macOS light/dark/enlarged captures all pass in CI using the debug silent UI harness. Native room UI, background media integration, [Apple networking](validation/2026-11-30-native-transport-investigation.md) and secure credential adapters remain to be implemented; device transitions and physical audio behavior remain unverified.

## Android app

Kotlin, Jetpack Compose, coroutines, StateFlow, gRPC Kotlin, Protocol Buffers, OkHttp where justified, Coil for artwork, Android Keystore, Media3, JUnit, and the official MusicKit Android SDK only after capability verification. Match the information architecture and branding while respecting Android navigation and media conventions.

## Screens

- Now Playing: artwork, title, artist, progress, previous/play/next, shuffle, repeat, queue, Jam, supported audio output.
- Jam: room name, host and participants, invite code/link/QR, queue, voting, readiness, sync status, settings, leave/end.
- Developer diagnostics: current RTT, offset, uncertainty, jitter, observed/expected position, drift, schedule, preparation duration, correction count, dropped events, connection state, state version, and real-time graphs. Demo controls inject latency, jitter, loss, drift, slow preparation, and disconnects.

## Design and accessibility

Original appljamkit branding with Apple Music-inspired restraint: accent `#FA2D48`, dark background `#1C1C1E`, secondary surface `#252527`, system typography, light and dark themes, rounded artwork, subtle separators, editorial hierarchy, restrained blur, and native motion. Avoid a generic dashboard and avoid impersonating Apple. Support Dynamic Type, screen readers, reduced motion, macOS keyboard navigation, contrast, and native touch targets. Disable unavailable actions with a clear reason.
