# ADR 0016: Android local demo client

Status: Accepted; initial app implemented. Build, runtime, and visual evidence have separate scopes in the validation record. Room networking and synchronized native audio remain unfinished.

Context: The repository had no native client tree. The existing client definition requires Kotlin/Compose and an original demo audio provider before enabling MusicKit. The user confirmed that Android should open with a local demo player first.

Decision:

- Add `android/` with a pinned Gradle wrapper/distribution checksum, AGP 8.13.2, Kotlin and Compose compiler 2.2.21, Compose BOM 2025.08.01, Media3 1.8.0, JDK 21, compile/target SDK 36, minimum SDK 26, and build tools 35.0.0. Tool downloads and SDK state remain ignored under `.tooling` in this workspace. Do not require a global SDK/JDK install or commit local SDK paths.
- Start with independent local listening. Listen provides real player controls and progress, Library searches/selects original demo tracks, and Jam explains unavailable connection controls. No fake participants, RTT, drift, account, or MusicKit authorization state is shown. The initial build requests no network/media-storage permission.
- Synthesize three original 30-second tracks to bounded private WAV cache files off the main thread. Use 22,050 Hz mono PCM, explicit amplitude bounds, deterministic note patterns, and faded edges. Temporary files are unique and deleted on cancellation/failure; final cache contains at most the three catalog files. This is authored test audio, not provider content.
- Keep `AudioProvider` separate from views. The Media3 adapter owns ExoPlayer, audio focus/noisy-route handling, preparation timeout, seek, position observation, cancelable elapsed-time deadline dispatch, and release. Preparation/selection cancellation prevents old callbacks from replacing a new selection. A local deadline dispatch is best effort, with no sample-accurate or audible-alignment promise.
- Use an Android ViewModel and lifecycle-aware StateFlow collection. Preserve ownership across configuration changes. Pause/cancel pending starts when the app enters the background; background media sessions/services will be a separate stage.
- Follow native Material 3 components and the existing brand. Use semantic light/dark colors, system typography, accessible control labels and slider semantics, safe/system/keyboard insets, compact navigation bar and an expanded navigation rail, and native Back handling. Decorative cover and launcher vectors are original geometric motifs, not playback measurements.
- JVM tests cover deterministic PCM headers/size/amplitude/input bounds and catalog behavior. Connected Compose tests cover library selection/play-pause and explicit unavailable room controls. Record whether those tests actually ran on an emulator or hardware. Compilation does not establish UI correctness or audible behavior.

Consequences: Android now has a real local demo provider and native app foundation. This does not implement generated Kotlin gRPC contracts, TLS/token provisioning, server rooms/queue/recovery, native synchronization, background media controls, playlists/devices/history, or MusicKit. Those remain part of the full product scope. Apple still requires macOS/Xcode.

Validation: [Android validation record](../validation/2026-11-28-android.md).

Official sources reviewed 2026-11-28: [AGP compatibility](https://developer.android.com/build/releases/agp-8-13-0-release-notes), [Compose compiler plugin](https://developer.android.com/develop/ui/compose/setup-compose-dependencies-and-compiler), [Media3 player](https://developer.android.com/media/implement/playback-app), [Compose accessibility](https://developer.android.com/develop/ui/compose/accessibility), and the existing [MusicKit integration gate](../musickit-limitations.md). No MusicKit API is enabled by this decision.
