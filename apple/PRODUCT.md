# Apple product

## Platform

iOS 18, iPadOS 18 and macOS 15, native SwiftUI. Swift, Kotlin and Go constraints in AGENTS.md apply.

## Product purpose and users

Inherit docs/product.md and docs/clients.md: hosts and guests share queues while each device plays independently resolved audio. The user confirmed local demo playback first for Android; the Apple implementation follows that existing first-run pattern, without blocking local listening on sign-in.

## Capabilities and evidence

Original demo catalog, PCM, AVAudioEngine, control-session libraries and native environment guards exist. The application stage adds local selection, play/pause, seek, saved demos and explicit native audio reopening. Actual application builds, UI rendering, UI interaction, native library tests and physical audio measurements are separate gates. Room UI/authentication, background media, secure credentials and MusicKit remain incomplete until their own implementations and evidence exist.

## Brand and accessibility

Preserve Jamkit, the existing red family, original wave artwork, system text styles and native controls. Use system appearance, Dynamic Type, VoiceOver labels, keyboard navigation, minimum native touch targets and safe areas. No fabricated rooms, provider availability or timing metrics.
