# ADR 0001: One owner per active room

Status: Accepted for initial implementation.

Context: Queue and playback mutations need a total order, while rooms must operate concurrently. Shared mutable state and per-event database transactions add contention and latency.

Decision: A single goroutine owns each active room. Commands enter a bounded channel; outgoing sessions have independent bounded queues. The actor serializes events and publishes snapshots. PostgreSQL holds durable data, not synchronization ticks.

Consequences: One slow participant cannot block a room. A room belongs to one process and is lost on restart. Horizontal scaling later needs explicit room routing and ownership transfer.
