# Jamkit Apple application

Open [Jamkit.xcodeproj](Jamkit.xcodeproj) in Xcode 26.3 or newer. Select `Jamkit-iOS` for iPhone/iPad or `Jamkit-macOS` for desktop. The local Swift package supplies JamkitUI and its native dependencies. Configure your signing team to install on a physical device; CI builds with signing disabled and uses its own simulator.

The app opens original local demos. Saved demos stay in the app's preferences. Native room sign-in/UI and MusicKit remain unavailable. This is a local-player application stage, not a production release or an audio-alignment result.

Debug UI automation explicitly passes `--ui-testing` to select a silent software resource. `--reset-audio` additionally exercises explicit resource reopening. These switches do not exist in release builds. Native library/offline tests separately verify AVAudioEngine behavior.

The geometric app icon is original Jamkit wave artwork, matching the repository's Android mark. AppIcon and MacAppIcon contain procedural renderings of that motif; no external artwork or generated photography is used. Covers are drawn directly in SwiftUI Canvas.

macOS uses one retained AppKit window hosting the shared SwiftUI screens. Dock reopen and Window → Jamkit reuse it; closing pauses playback, and quitting awaits resource cleanup. This startup correction awaits native validation; see [ADR 0034](../../docs/adr/0034-macos-window-ownership.md). iOS retains its SwiftUI single-scene owner.
