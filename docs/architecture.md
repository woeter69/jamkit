# System architecture

## Components

- **Go server:** single process containing authentication, room registry, room actors, queue rules, playback scheduler, clock exchange, transport, persistence workers, and telemetry.
- **Room actor:** one goroutine owns all mutable active room state. Commands enter a bounded channel. The actor validates identity, permissions, state version, and request ID; applies one event at a time; publishes immutable snapshots and bounded outgoing messages. Different rooms run concurrently.
- **Connection session:** a receive loop validates inbound events and forwards commands; a single send loop owns each gRPC stream write. A slow client's bounded outgoing queue overflows and that connection is closed without stopping the room.
- **PostgreSQL:** durable identity, preferences, playlists, saved rooms, history, and devices. It is absent from playback ticks and clock samples.
- **Clients:** native provider adapters and synchronization engines, independent of room networking.
- **Simulator:** headless Go participant using a virtual provider and configurable clock, delay, loss, preparation time, and reconnection.

## Ownership and lifecycle

A registry maps room ID to one owner in the current process. Room actors have context cancellation, idle expiry, participant and queue limits, bounded channels, and graceful shutdown. Actor panic recovery logs the failure and closes the room; it never silently reports success. On process restart, active in-memory rooms and schedules are lost; persisted saved rooms may be reopened as new active sessions, and clients receive explicit recovery state. No split-brain room ownership is permitted. Later horizontal scaling routes a room ID to one instance and migrates ownership with a versioned lease or equivalent coordinated handoff, subject to measured need.

The current room actor expires after ten minutes without connected participants and records last successful activity. The demo registry removes expired actors and their invitations and caps itself at 128 rooms. Panic recovery, durable saved-room reopening, and cross-instance ownership are still design requirements rather than implemented behavior.

## Resource protection

Cap rooms, participants per room, inbound/outbound queue sizes, message bytes, event rate, history jobs, and idle lifetime. Reject overload explicitly. Never leave blocked sends in actor code. Track goroutine and memory growth under load.

## Initial technology choices

Go net/http hosts health, metrics, and pprof under restricted configuration. gRPC-Go serves typed room traffic with TLS. pgx and sqlc generate data access from explicit SQL. slog supplies structured logs; OpenTelemetry traces and Prometheus metrics describe request, fan-out, schedule, and persistence behavior. Docker Compose is for development, with a single backend and PostgreSQL. QUIC is a future experiment, not a second initial transport.

## Repository shape

`backend/`, `protocol/appljamkit/v1/`, `benchmarks/`, and `scripts/` now contain the Go foundation and headless control path. The Apple and Android client trees, native audio providers, and production infrastructure remain future stages; see [implementation status](status.md). Native build tool layouts may differ while responsibilities remain separate.
