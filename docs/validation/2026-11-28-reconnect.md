# Participant recovery and drift validation — 2026-11-28

Environment: Linux amd64, Go `go1.27.4-X:nodwarf5`. GitHub main was checked with `git ls-remote origin refs/heads/main` and remained `04af2f02595cdef076e284f04026164a442701fd`, matching the fetched `origin/main`. No new upstream commit needed merging. Existing local work was preserved.

Changes: [ADR 0014](../adr/0014-participant-reconnect-and-observed-drift.md) documents bounded participant stream retries, snapshot reconciliation, command uncertainty, worker/timer lifecycle, recovery readiness, and elapsed-mode drift observations. The participant event loop is in `backend/cmd/participant/session.go`; CLI/bootstrap/token handling remains in `main.go`.

## Checks

Writable caches: `GOCACHE=/tmp/jamkit-go-cache GOMODCACHE=/tmp/jamkit-go-mod`.

- `go -C backend test -race -count=3 ./cmd/participant ./internal/transport ./internal/room` passed before extracting the event loop into its own file. This repeated the TLS fault tests and drift regressions three times; it is not a load benchmark.
- `make migrate` confirmed schema version 2 on the private PostgreSQL 17.11 instance.
- Final `make test`, `make race`, and `make vet` passed with `JAMKIT_TEST_DATABASE_URL` pointing to the private `/tmp` Unix socket database. [Fresh test output](2026-11-28-reconnect-test.txt) and [race output](2026-11-28-reconnect-race.txt) are retained. The database was stopped after validation; no external database was changed.
- `make demo` passed the deterministic virtual-clock demonstration.
- `go -C backend run ./cmd/simulator -network` passed the three-client TLS loopback control demonstration. [Raw output](2026-11-28-reconnect-network.json) is retained. Its timer diagnostics are not audio alignment or capacity measurements.
- Buf lint and breaking checks against fetched `origin/main` passed. This stage did not change protobuf definitions or generated stubs.
- `git diff --check` passed.

## Regression evidence

- Actual JWT-authenticated TLS room service with a lost queue reply: one room creation, one queue mutation, one play request, two connections, at least five fresh probes on recovery, and one timer trigger.
- Lost schedule delivery: snapshot recovery follows the existing scheduled timeline with the same mutation/creation counts and fresh clock probes.
- Disconnect before queue application: the recovered snapshot cannot prove the pending outcome; the client reports command uncertainty and does not replay it.
- Injected `Aborted`, `PermissionDenied`, unchanged-token `Unauthenticated`, and `NotFound`: one stream attempt, preserving terminal receive status. Repeated `Unavailable` exhausts the configured retry budget.
- A blocked stream send times out and cancels workers. A blocked writer cannot expand the bounded 16-event outgoing queue.
- A preparing snapshot with immediate local preparation and a delayed completion marker recovers successfully; readiness no longer aborts recovery before the marker.
- A position report observed 600 ms before processing produces zero drift through the gRPC service. Actor tests reject negative, pre-reference, future, and expired observations.
- Existing full room, library, storage, migration, participant timing, separate-process, and shutdown suites remain green.

## Limits

The race detector covers in-process tests; helper processes built by existing subprocess tests use ordinary `go build`. TLS losses are injected at application stream boundaries, not at the packet layer. Token file rotation, actual network switches, device suspend, native lifecycle behavior, audible output, deployment, GitHub CI execution, and performance targets are not proven by these checks. Legacy-mode drift comparison still uses receipt time. Automatic recovery cannot recreate lost in-memory rooms or resolve every ambiguous command outcome. Native apps and MusicKit integration remain unfinished.
