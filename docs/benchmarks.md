# Performance and validation plan

These are targets, not measurements: server event processing p99 below 1 ms under a defined workload; 10,000 concurrent connections per instance as a scaling target; typical control payload below 256 bytes before transport overhead; favorable LAN clock error below 5 ms; controlled LAN test-audio alignment below 10 ms; controlled remote test-audio alignment below 50 ms.

## Required measurements

Report hardware, OS, Go version, connection count, rooms, participants per room, event mix/rate, network profile, run duration, warmup, and raw command. Collect p50/p95/p99 event processing and fan-out latency, throughput, CPU, RSS, allocations/op, GC pauses, goroutines, reconnect time, clock error, reported position drift, and audible output offset where instruments permit. Label simulated, test-audio, and MusicKit results separately.

Use Go benchmarks, `go test -race`, `go vet`, pprof, execution trace, Prometheus, a custom gRPC load generator, and Linux `tc netem` scenarios. Test normal, bursty, slow-consumer, packet-loss, jitter, sleep/reconnect, and many-room distributions. Record confidence intervals or multiple runs before optimizing. Performance claims are accepted only when linked to a reproducible report and raw data.

## Correctness gates

Deterministic fake-clock tests for offset and uncertainty, position prediction, scheduling, drift policy, queue order, permissions, duplicate/stale events, slow-client isolation, backpressure, reconnect, host migration, expiration, shutdown, and persistence. Integration tests run multiple simulator clients. Native tests use XCTest and JUnit. A race-detector pass is required for Go room and transport changes.
