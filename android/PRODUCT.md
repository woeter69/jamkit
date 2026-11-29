# Product

<!-- impeccable:product-schema 1 -->

## Platform

android

## Stack

Kotlin, native Jetpack Compose UI, coroutines/StateFlow, and Media3 for original local audio. Follow the root AGENTS.md technology constraints. Generated Protocol Buffers and gRPC Kotlin now compile in separate protocol/network modules. Debug development connection, verified identity, room session and native playback binding are now wired. Production sign-in remains a separate stage.

## Users

Hosts and guests who want a shared music queue and independent local playback on their devices. The first native stage serves a listener trying original demo audio without an account.

## Product Purpose

Implement the Android portion of the existing [product definition](../docs/product.md) and [native client definition](../docs/clients.md). The user confirmed that the app should open with the local demo player first. Preserve that first-run flow when networking is added.

## Capabilities and Constraints

Current stage: original local synthesized tracks, search, preparation, play/pause, seek, previous/next selection, real provider-reported position, plus debug-only room connection, real queue/participant controls, recovery and synchronization diagnostics, plus invitation links and QR display. Incoming links require explicit authenticated confirmation to the displayed server. Active room bindings observe native default-route hints and fence local output until timing is recalibrated; physical handovers remain unverified. Exhausted transient sessions now offer explicit reconnect from Listen/Jam while retaining uncertainty and recovery floors; credentials and process survival remain separate gates. Production room sign-in and Apple Music remain unavailable. No fake room membership or timing measurements are shown by the app. Background media service, production identity and native MusicKit capabilities remain future work. No audible alignment claim without device evidence.

## Brand Commitments

Use appljamkit/Jamkit branding and the restrained red identity already defined in docs/clients.md. Native Material 3 navigation and controls take priority over imitation of an Apple interface. Light/dark themes and accessible system typography are required.

## Accessibility & Inclusion

Respect font scaling, screen readers, native touch targets, system Back, safe areas, and keyboard insets. Adapt navigation for compact and expanded widths. Unavailable controls must explain why they are unavailable.

## Evidence on Hand

The Go backend, protobuf contracts, and validation records exist in the repository. JVM tests, APK builds, emulator UI checks, and physical audio behavior are distinct forms of evidence; document the checks actually performed.
