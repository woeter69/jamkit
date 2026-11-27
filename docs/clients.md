# Native client definition

## Shared provider contract

Each platform defines provider-neutral operations: search, resolve track, prepare, play, pause, seek, status, position, duration, capabilities, and observation stream. Capability flags identify scheduling, seeking, position resolution, and output controls. Network and sync logic depend on this contract, not MusicKit directly.

Demo providers use original synthesized or properly licensed local audio. Apple uses AVAudioEngine for controlled test audio; Android uses native media playback APIs and Media3 for supported controls and test audio. The Go simulator has a deterministic virtual provider. AppleMusicProvider uses only verified official APIs and is a separate adapter.

## Apple app

Swift, SwiftUI, Swift Concurrency and actors, gRPC Swift, SwiftProtobuf, MusicKit, Keychain, and XCTest. iOS navigation: Home, Browse, Search, Library, Jam; persistent mini-player opens full-screen Now Playing. macOS: sidebar, browsing area, persistent controls, collapsible queue/Jam pane. Native audio and synchronization run outside view state. SwiftUI is compiled and tested only on macOS with Xcode.

## Android app

Kotlin, Jetpack Compose, coroutines, StateFlow, gRPC Kotlin, Protocol Buffers, OkHttp where justified, Coil for artwork, Android Keystore, Media3, JUnit, and the official MusicKit Android SDK only after capability verification. Match the information architecture and branding while respecting Android navigation and media conventions.

## Screens

- Now Playing: artwork, title, artist, progress, previous/play/next, shuffle, repeat, queue, Jam, supported audio output.
- Jam: room name, host and participants, invite code/link/QR, queue, voting, readiness, sync status, settings, leave/end.
- Developer diagnostics: current RTT, offset, uncertainty, jitter, observed/expected position, drift, schedule, preparation duration, correction count, dropped events, connection state, state version, and real-time graphs. Demo controls inject latency, jitter, loss, drift, slow preparation, and disconnects.

## Design and accessibility

Original appljamkit branding with Apple Music-inspired restraint: accent `#FA2D48`, dark background `#1C1C1E`, secondary surface `#252527`, system typography, light and dark themes, rounded artwork, subtle separators, editorial hierarchy, restrained blur, and native motion. Avoid a generic dashboard and avoid impersonating Apple. Support Dynamic Type, screen readers, reduced motion, macOS keyboard navigation, contrast, and native touch targets. Disable unavailable actions with a clear reason.
