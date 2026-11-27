# appljamkit

**Different devices. Same beat.**

appljamkit is a proposed native collaborative listening platform for Apple Music and independent demo audio. This repository is a **project definition only**. It contains no running server, mobile app, generated protocol code, or verified MusicKit integration.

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
- [Benchmarks and acceptance](docs/benchmarks.md)
- [Decisions](docs/adr/README.md)

## Status

Planning. No performance target is a measured result. No Apple Music permission or technical capability is assumed. Implementation starts only after this definition is reviewed.
