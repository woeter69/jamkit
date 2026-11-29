# Performance and validation plan

## Current measurement status

An initial room-actor microbenchmark has been recorded below. No gRPC capacity or audio timing measurement has been recorded yet. The TLS loopback demo reports one run's Go timer dispatch and virtual clock estimates; those values are diagnostics for that run, not a capacity or audio synchronization claim.

### Room-actor baseline, 2026-11-28

Command, from `backend/`: `go test ./internal/room -run '^$' -bench '^BenchmarkRoom' -benchmem -benchtime=1s -count=3`. [Raw output](../benchmarks/room-actor-2026-11-28.txt). Host: Linux 6.18.53, Go 1.26.7, amd64, Intel Core i7-13620H, 16 logical CPUs, 15 GiB RAM. These were three local runs per workload on an otherwise normally used development machine, without CPU pinning or a controlled power profile.

`State` sends a sequential state-read command to an actor with one participant and an empty queue. `Queue fan-out` sends sequential move mutations on a one-item queue with 1, 8, or 32 participants. Every participant event is consumed before the next mutation. The benchmark percentiles include client channel submission, actor work, response wait, and, for fan-out, reading all participant channels. They do not isolate server event-processing time or include protobuf, gRPC, TLS, a network, or audio.

| Workload | ns/op across 3 runs | p50 ns | p95 ns | p99 ns | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| State, 1 participant | 1,920–2,166 | 1,688–1,823 | 3,525–4,201 | 7,280–8,443 | 416 | 3 |
| Queue fan-out, 1 participant | 3,034–3,096 | 2,513–2,683 | 6,311–6,466 | 10,395–10,694 | 631 | 6 |
| Queue fan-out, 8 participants | 3,664–4,285 | 2,918–3,583 | 7,725–8,361 | 11,698–13,173 | 743 | 6 |
| Queue fan-out, 32 participants | 6,671–6,944 | 5,888–6,037 | 10,225–10,839 | 13,518–16,532 | 1,126 | 6 |

This historical upstream baseline predates the current connection takeover and playback control changes; it has not been rerun for those changes. It cannot validate the p99 server target or a concurrent-connection target. CPU utilization, RSS, GC pauses, and network fan-out latency still need a controlled load run.

These are targets, not measurements: server event processing p99 below 1 ms under a defined workload; 10,000 concurrent connections per instance as a scaling target; typical control payload below 256 bytes before transport overhead; favorable LAN clock error below 5 ms; controlled LAN test-audio alignment below 10 ms; controlled remote test-audio alignment below 50 ms.

The load generator now defaults to a 50 ms pause between requests per stream to respect the development server event budget. Reports include `event_interval_millis`; aggregate operations/second includes pacing and is not maximum capacity. `-event-interval 0` deliberately tests overload and may receive `ResourceExhausted`. The service and load generator retain a global ceiling of 512 active streams; the standalone server now also caps concurrent RPC handlers at 64 per socket IP and eight per verified subject, and applies shared admission rates across methods/services. A single-source load check can reach those policy limits first. See [ADR 0025](adr/0025-shared-rpc-admission.md). 10,000 remains a future scaling target.

## Required measurements

Report hardware, OS, Go version, connection count, rooms, participants per room, event mix/rate, network profile, run duration, warmup, and raw command. Collect p50/p95/p99 event processing and fan-out latency, throughput, CPU, RSS, allocations/op, GC pauses, goroutines, reconnect time, clock error, reported position drift, and audible output offset where instruments permit. Label simulated, test-audio, and MusicKit results separately.

Use Go benchmarks, `go test -race`, `go vet`, pprof, execution trace, Prometheus, a custom gRPC load generator, and Linux `tc netem` scenarios. Test normal, bursty, slow-consumer, packet-loss, jitter, sleep/reconnect, and many-room distributions. Record confidence intervals or multiple runs before optimizing. Performance claims are accepted only when linked to a reproducible report and raw data.

## Correctness gates

Deterministic fake-clock tests for offset and uncertainty, position prediction, scheduling, drift policy, queue order, permissions, duplicate/stale events, slow-client isolation, backpressure, reconnect, host migration, expiration, shutdown, and persistence. Integration tests run multiple simulator clients. Native tests use XCTest and JUnit. A race-detector pass is required for Go room and transport changes.

Before native client work, demonstrate these clock and recovery cases in the simulator:

- Wall-clock steps leave the monotonic playback timeline unchanged; a new clock ID or room session rejects old samples and schedules. Client sleep invalidates clock estimates and pending starts. Server suspend behavior is separately validated on the deployment OS.
- Asymmetric delay, aged samples, send queue delay, and clock drift do not produce unjustified accuracy claims; negative-delay or mismatched probes are rejected.
- Disconnect after prepare, schedule, pause, or seek; replay rebuilds state without executing historical provider actions. Live mutations arriving during recovery or clock sampling supersede older generations.
- Private replies interleaved with room events create no sequence gaps. Missing/evicted history, an ahead-of-server cursor, or a full recovery queue causes snapshot recovery or an explicit disconnect.
- Seek/pause cancels scheduled callbacks; queue edits preserve valid schedules. Zero ready participants pause with failure, partial readiness permits progress, and one participant buffering does not pause the room.
