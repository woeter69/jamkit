# ADR 0033: SwiftUI local application and audio ownership

Status: Implemented; platform application build and visual/interaction verification pending.

## Context

The repository has native audio and synchronization libraries, but no Apple application owner or screen. The existing product definition calls for native navigation and a persistent player. Android already opens local demos first. The Apple app should expose genuine original audio immediately, without pretending production identity or room UI exists.

## Decision

- Add a portable observable `LocalDemoPlayer` and a `LocalAudioResource` ownership contract. Start silently. An explicit Play prepares and plays the selected catalog item; previous/next, seek, shuffle selection, repeat and saved demos use real model operations. Only catalog identifiers are persisted in the bounded saved-demo preference. No credentials are stored in UserDefaults.
- Keep one serialized operation. Pause/cancel synchronously before replacement, join preparation before reuse, fence callbacks by resource identity, and close the old native owner before creating a replacement. Concurrent close callers join the same cleanup. Retain the last observed position for explicit retry/reopening. A root view task owns polling and cleanup; rendering does not supply timing input.
- Add `AppleLocalAudioResource` to own the native demo provider, its audio monitor and application/sleep subscriptions. Media/engine reset remains paused until the user invokes Restart audio, which creates fresh native objects. Loss of audio services prevents premature retry. Source callbacks after replacement cannot change the new player's state. Local actions do not mutate a room.
- Add `JamkitUI` and native iOS/macOS application targets in `apple/Apps/Jamkit.xcodeproj`. Inherit the established red/wave identity, semantic system surfaces and text styles. Use native tabs/sidebar, lists, sheets, sliders and SF Symbols. Home opens local demos; Browse, Search, saved Library and an explained unavailable Jam destination retain the intended information architecture. A persistent player opens Now Playing.
- Preserve foreground-only iOS behavior and macOS sleep handling. App/background media ownership, native room UI, production identity/Keychain and MusicKit remain separate work. Do not advertise those as working merely because the shell contains their destination.
- A debug-only UI harness uses an explicitly selected silent resource to exercise controls and reset recovery. Release applications always use the native resource. UI harness screenshots/tests do not establish physical audio output or synchronization. Platform CI separately builds the real app and native libraries. Use installed simulator identifiers, inspect Xcode/runtime availability, retain build/test summaries and native screenshots, and review rendered light/dark/enlarged-text layouts.
- Saved-demo preferences use the app's own UserDefaults domain. Include a privacy manifest describing that access; no tracking or collected-data declaration is added. Original icon and cover geometry are derived from the repository's wave motif, not provider artwork.

## Consequences

This creates a usable local application surface and explicit reopening path. The overall client remains incomplete until room/authentication, background media, native networking/credential adapters and device checks are implemented and verified. Xcode application builds, simulator interaction, native renders and physical audio measurements are separate evidence scopes.

## Sources

Reviewed 2026-11-30: [native client definition](../clients.md), Android PRODUCT/DESIGN, Apple's [App](https://developer.apple.com/documentation/swiftui/app), [Observation](https://developer.apple.com/documentation/observation/observable()), [privacy API declarations](https://developer.apple.com/documentation/bundleresources/describing-use-of-required-reason-api), [Xcode result tooling](https://developer.apple.com/documentation/xcode-release-notes/xcode-16_3-release-notes) and current [Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) section 3.3.6(D). MusicKit remains disabled; no distributed-playback permission is inferred.

The initial local application explicitly permits one iOS scene and one macOS window, so independent windows cannot open concurrent local audio owners. CI inspects the built iOS scene manifest. Full-screen Now Playing on iOS and the native macOS sheet preserve the client presentation contract; accessibility text sizes stack secondary playback options vertically.

At accessibility text sizes, omit decorative full-size covers so primary actions precede secondary content. The persistent player retains full spoken title/status with bounded visible lines; scrollable controls remain reachable. The dedicated iOS Search destination explicitly requests an always-visible navigation search field.
