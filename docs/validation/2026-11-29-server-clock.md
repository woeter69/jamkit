# Server clock failure validation — 2026-11-29

## Change

The standalone Go server now stops after a detected wall/elapsed discontinuity. A shared latched guard checks RPC admission/completion, stream send/receive boundaries, readiness and idle connections. Failure cancels room actors, force closes gRPC and returns a distinct fatal error. Restart remains external. [ADR 0024](../adr/0024-server-clock-discontinuity-shutdown.md) records the availability tradeoff and detection limits.

No Android source, protocol schema or transport-service constructor changed in this stage. Android remains local-demo-first. The user confirmed no device or accelerated runner is available; no emulator or connected instrumentation run was attempted.

## Evidence

Toolchain: Go `go1.27.4-X:nodwarf5 linux/amd64`; PostgreSQL 17.11 disposable local instance on a Unix socket, schema migrations supplied by the existing integration tests. GitHub `main` was rechecked and remains `04af2f02595cdef076e284f04026164a442701fd`; local uncommitted work is not covered by upstream CI.

With `JAMKIT_TEST_DATABASE_URL` pointing to the local disposable PostgreSQL instance:

```sh
go -C backend test -json -count=1 ./...
go -C backend test -json -race -count=1 ./...
go -C backend vet ./... ./internal/transport/testdata/androidfixture
go -C backend test -race -count=20 -run 'TestClock' ./cmd/server
go -C backend build -o "$PWD/.tooling/jamkit-server" ./cmd/server
git diff --check
```

Both full runs passed **118 test cases including subtests across 16 packages**, with no failures or skips. PostgreSQL was stopped after the full/race/vet checks. The clock tests also passed twenty consecutive repetitions under the race detector. Server compilation, vet and whitespace checks passed.

Tests cover stopped elapsed progress, backward wall/elapsed changes, ordinary matching progress, permanent failure latching, rejection before a unary handler, rejection after a handler that may have applied work, stream admission and message boundaries. The TLS integration test creates a real authenticated room and active stream, injects a one-second wall/elapsed divergence with no further incoming traffic, waits for fatal shutdown, verifies stream termination, then starts a replacement server instance and verifies new clock/room/session identities and rejection of the old room ID. The two-second test deadline is an observation bound in this host test, not a physical suspend latency guarantee.

Raw evidence: [full tests](2026-11-29-server-clock-tests.jsonl), [race tests](2026-11-29-server-clock-race.jsonl), [vet output](2026-11-29-server-clock-vet.txt), [twenty clock repetitions](2026-11-29-server-clock-repeat.txt), [whitespace output](2026-11-29-server-clock-diff-check.txt), and [changed server source/binary hashes](2026-11-29-server-clock-hashes.json). Successful vet and whitespace output files are empty. The hash inventory covers the stage's server files and local binary, not every dependency in the worktree.

## Limits

Injected divergence is not physical suspend. There is no process supervisor or automatic restart test, in-process generation rotation, audible output measurement, device UI capture, or new Android build claim. The integration test replaces a server instance within the test process. Previously sent packets and work applied before a failed response remain potentially uncertain. The check cannot guarantee an execution deadline while the host is suspended or unscheduled, and matching wall/elapsed sleep progress need not trigger it. All active rooms end on detection, including false positives caused by wall steps; durable RPCs are interrupted too.

The [Go monotonic-clock documentation](https://pkg.go.dev/time#hdr-Monotonic_Clocks) was reviewed for suspend limitations. The current [Apple Developer Program License Agreement, MusicKit section](https://developer.apple.com/support/downloads/terms/apple-developer-program/Apple-Developer-Program-License-Agreement-English.pdf) was rechecked; this stage introduces no MusicKit implementation or claim of permission. Physical device/audio validation, production sign-in, Apple implementation and the MusicKit product-policy gate remain open.
