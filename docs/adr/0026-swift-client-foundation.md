# ADR 0026: Swift client contracts and recovery foundation

Status: Accepted; portable foundation implemented. Apple SDK and app work remain open.

## Context

The Go and Android paths use shared schemas and explicit clock/session recovery, but no Swift contracts or client logic existed. The native Apple app needs independently testable state validation before wiring networking, audio and SwiftUI. This environment has no macOS/Xcode runner; Linux compilation cannot prove Apple framework behavior.

## Decision

- Add a Swift package under `apple/`, using Swift language mode 6 and tools version 6.2. Separate `JamkitProtocol` from `JamkitCore`; keep view and provider state out of both for this foundation stage.
- Pin SwiftProtobuf 1.41.0, gRPC Swift 2.4.4 and its protobuf integration 2.5.0. Check in `Package.resolved` with all resolved revisions, including Swift Collections. Match generator and runtime versions.
- Generate public Swift messages and client declarations from all root schemas using `buf.gen.swift.yaml` and `make proto-swift`. Keep the Go generation entry point independent. There are no hand-maintained Swift copies of wire types.
- Declare iOS 18/macOS 15 minimum deployment versions to match gRPC Swift 2's platform requirements. These declarations do not claim an Apple SDK build. A future network adapter must select and verify a TLS-capable transport separately.
- Implement an actor-owned-by-convention, Sendable value replica for one stream attempt. Require one matching snapshot and `RecoveryComplete` before command stamping; fence clock/session changes, unsigned sequence gaps/regressions, invalid playback and unknown payloads. Retain private replies outside the shared cursor; ignore duplicate shared events and older playback generations. Commit validated candidate state atomically at the value level, leaving the replica unchanged after an error.
- Keep the server's 64 KiB payload limit in the protocol module and apply it before decoding a room event. A future transport must enforce the bound before allocating inbound messages too.
- Test with XCTest and a separate bounded Go protobuf fixture. Cover bytes in both directions, all six schema groups, maximum unsigned counters, large elapsed counters, Unicode and unknown-field retention. The fixture is a serialization check, not a networking/audio implementation.
- Add a Linux foundation CI workflow using the official Swift 6.4.2 Ubuntu image, generation drift checks, fixture tests and XCTest reports. Its configuration is local until published and run; Apple CI remains a separate gate.

## Consequences

The package is usable as a tested foundation, not as an Apple app. SwiftUI, AVAudioEngine, Keychain, network TLS/credentials, session ownership/retries, command uncertainty/floors, clock sampling and provider synchronization still need implementation and platform validation. A fresh replica alone is not permission to replay ambiguous commands after reconnect. No MusicKit adapter or synchronized Apple Music behavior is enabled.

On the current Arch-based host, the signed official Ubuntu Swift 6.4.2 toolchain needed local ncurses, tinfo, libxml2 and ICU compatibility libraries. Its default build service dropped the loader path for a link step. Local checks therefore select the native build backend explicitly; scripts otherwise use the toolchain default. This deprecated-backend workaround must not be presented as an Apple platform or container CI result.

## Sources

Reviewed 2026-11-29: [Swift Linux installation and signature verification](https://www.swift.org/install/linux/tarball/), [SwiftProtobuf generator/runtime guidance](https://github.com/apple/swift-protobuf), [gRPC Swift 2 platform requirements](https://swiftpackageindex.com/grpc/grpc-swift-2/main/documentation/grpccore/migration-guide), [MusicKit documentation](https://developer.apple.com/documentation/musickit), and [Apple Developer Program License Agreement](https://developer.apple.com/support/downloads/terms/apple-developer-program/Apple-Developer-Program-License-Agreement-English.pdf). Exact dependency APIs were also inspected in resolved package sources before use.

See the [validation record](../validation/2026-11-29-swift-foundation.md).
