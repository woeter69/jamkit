# appljamkit

**Different devices. Same beat.**

appljamkit is a proposed native collaborative listening platform for Apple Music and independent demo audio. The repository now contains a Go room actor with a bounded shared queue and server-enforced permissions, clock estimator, versioned playback timeline, headless demonstrations, a standalone TLS gRPC server with JWT verification, shared Protocol Buffers, and an initial PostgreSQL schema. It does not yet contain a mobile app or verified MusicKit integration.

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
- [Security](docs/security.md)
- [Native clients](docs/clients.md)
- [MusicKit limits](docs/musickit-limitations.md)
- [Development plan](docs/development.md)
- [Current implementation status](docs/status.md)
- [Benchmarks and acceptance](docs/benchmarks.md)
- [Decisions](docs/adr/README.md)

## Status

Early implementation. Run `cd backend && go run ./cmd/simulator` for a deterministic three-participant virtual schedule. Run `go run ./cmd/simulator -network` for three TLS loopback gRPC clients with independent simulated wall clocks, clock probes, a shared queue item, preparation, readiness, scheduled start, Go timer dispatch, a synthetic drift assessment, and a reconnect snapshot. Run `go test ./cmd/participant -run TestThreeSeparateProcessesSynchronize -v` for a separate-process server and three headless clients. These are control-plane demonstrations, not audio synchronization measurements or performance benchmarks. No performance target is a measured result. No Apple Music synchronization permission is assumed.
