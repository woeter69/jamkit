# appljamkit

**Different devices. Same beat.**

appljamkit is a proposed native collaborative listening platform for Apple Music and independent demo audio. The repository now contains a Go room actor with a bounded shared queue and server-enforced permissions, bounded clock estimator, elapsed playback timeline with clock/session identities, explicit snapshot recovery, pause/seek/resume, demo track completion and optional queue advancement, and room administration, fenced reconnect takeover, bounded headless client reconnect, headless demonstrations, a standalone TLS gRPC server with JWT verification, shared Protocol Buffers, and PostgreSQL-backed personal preferences and saved-room definitions. The `android/` tree now has a native local demo player, generated Kotlin gRPC clients, a TLS transport, and a validated room-session model, development room UI and native demo playback binding. Device audio validation and production sign-in remain unfinished. No verified MusicKit integration exists.

## Run the headless checks

Requires the Go version declared in [backend/go.mod](backend/go.mod).

```sh
make test
make race
make vet
make demo
```

The PostgreSQL integration check requires `JAMKIT_TEST_DATABASE_URL`; otherwise it is skipped. [Development instructions](docs/development.md) cover TLS credentials, the standalone server, separate participants, and load checks.

## Product goal

Friends create a private Jam room, share an invite, build a queue, and hear locally authorized playback aligned to a common server timeline. Each device plays its own audio. The first engineering milestone is a headless multiplayer demonstration using deterministic virtual audio clocks, followed by native demo audio on Apple and Android devices. Apple Music synchronization remains gated by SDK capability and platform policy review.

## Starting scope

- Go modular monolith with one sequential event loop per active room.
- Bidirectional gRPC over TLS, shared Protocol Buffers, PostgreSQL for durable records.
- Server-authoritative room state and scheduled playback, with NTP-inspired clock estimation.
- Go simulator and measurable latency, drift, concurrency, and recovery behavior.
- Native SwiftUI and Jetpack Compose clients after the headless engine is validated.

## Deliberate exclusions

No JavaScript, TypeScript, Node.js, React, React Native, Electron, Flutter, primary WebViews, ORM, Kubernetes, Redis, or message broker in the initial design. QUIC is experimental and separate from the first transport.

## Documents

- [Product and scope](docs/product.md)
- [Architecture](docs/architecture.md)
- [Protocol](docs/protocol.md)
- [Synchronization](docs/synchronization.md)
- [Data](docs/database.md)
- [Personal library RPCs](docs/library.md)
- [Security](docs/security.md)
- [Native clients](docs/clients.md)
- [MusicKit limits](docs/musickit-limitations.md)
- [Development plan](docs/development.md)
- [Current implementation status](docs/status.md)
- [Benchmarks and acceptance](docs/benchmarks.md)
- [Decisions](docs/adr/README.md)

## Status

Early implementation. Run `cd backend && go run ./cmd/simulator` for a deterministic three-participant virtual schedule. Run `go run ./cmd/simulator -network` for three TLS loopback gRPC clients with independent simulated elapsed-clock offsets, clock probes, a shared queue item, preparation, readiness, scheduled start, Go timer dispatch, a synthetic drift assessment, and a reconnect snapshot. Run `go test ./cmd/participant -run TestThreeSeparateProcessesSynchronize -v` for a separate-process server and three headless clients. These are control-plane demonstrations, not audio synchronization measurements or performance benchmarks. No performance target is a measured result. No Apple Music synchronization permission is assumed.

The [Android local demo app](android/README.md) uses native Kotlin/Compose and Media3 to play original synthesized audio without an account. Its [validation record](docs/validation/2026-11-28-android.md) distinguishes builds and JVM tests from emulator/device checks.

The [Swift client foundation](apple/README.md) now provides generated SwiftProtobuf/gRPC declarations, tested room-state recovery logic and a scoped TLS transport verified against Go on Linux. Linux and macOS SDK checks cover these libraries. The [original audio stage](docs/validation/2026-11-29-apple-audio.md) adds native offline-render validation and iOS simulator library builds; a native Apple app and device validation remain unfinished. The [native environment layer](docs/validation/2026-11-30-apple-environment.md) now connects lifecycle, audio and default-network hints to bounded timing recovery. The [SwiftUI application stage](docs/validation/2026-11-30-swiftui-app.md) supplies local-player source, AppKit macOS window ownership, and [iOS/macOS Xcode schemes](apple/Apps/README.md); at `63e8f73`, portable tests (129), macOS SDK library tests (159), macOS/iOS application builds, iPhone/iPad simulator interaction suites, and macOS light/dark/enlarged captures pass in CI using the debug silent UI harness, while physical audio output, native room UI, and device validation remain unfinished.
