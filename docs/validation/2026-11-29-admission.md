# Shared RPC admission validation — 2026-11-29

## Change

The standalone TLS server now shares rate and concurrent-handler budgets across JamService and LibraryService, keyed by canonical socket IP and verified JWT subject. IP admission precedes credential verification. Bounded registries prune only expired inactive entries, otherwise rejecting new keys at capacity. Streams hold concurrency reservations until their handler ends; cleanup is idempotent. [ADR 0025](../adr/0025-shared-rpc-admission.md) defines the initial limits and availability tradeoffs.

The clock fence remains the outer interceptor. Existing service authentication/authorization, stream expiry, per-stream event budget, room/stream caps and durable-operation limits remain in effect. The local demo fixture does not install standalone admission. No Android source or schema changed in this stage.

## Commands and results

Go `go1.27.4-X:nodwarf5 linux/amd64`; disposable PostgreSQL 17.11 with `JAMKIT_TEST_DATABASE_URL` set to the local private Unix-socket instance:

```sh
go -C backend test -json -count=1 ./...
go -C backend test -json -race -count=1 ./...
go -C backend vet ./... ./internal/transport/testdata/androidfixture
go -C backend test -race -count=20 -run 'Test(RequestLimiter|SocketIP|RPCAdmission)' ./internal/transport
go -C backend build -o "$PWD/.tooling/jamkit-server" ./cmd/server
git diff --check
```

Both full runs passed **126 test cases including subtests across 16 packages**, with no failures or skips. The focused admission tests passed twenty repetitions under the race detector. Vet, server build and whitespace checks passed. PostgreSQL was stopped after the checks. The full suite includes the existing separate-process standalone server/load test and clock-discontinuity TLS tests; subprocess helper binaries are ordinary builds and are not themselves race-instrumented.

New deterministic tests cover:

- Matching refill, partial refill, burst saturation and backward injected time.
- A hundred concurrent admission attempts sharing four slots, exact accounting and cleanup.
- Idempotent release; handler error and panic unwinding; denied account admission releasing the IP slot.
- Registry capacity, failure without eviction of recent keys, expiration of inactive keys, and preservation of active reservations.
- Socket address normalization, missing/non-TCP rejection and ignored forwarding metadata.
- Invalid authentication consuming IP tokens without allocating account keys; rotated tokens, forged identity headers and different source IPs preserving the account budget.

New real TCP/TLS 1.3 checks freeze admission refill time for deterministic quotas. Room and library calls across two connections consume the same budgets. An authenticated library call with no configured database still consumes admission before returning its normal error. Rotated JWTs and different forwarding metadata do not bypass the account budget. Another subject retains its independent account allowance; both connections exhaust one aggregate socket-IP allowance. A rejected CreateRoom does not reach the room registry. An active stream blocks a second stream and unary call under a one-slot test policy; another account remains usable. Canceling the stream frees the slot for a later call.

Evidence: [full tests](2026-11-29-admission-tests.jsonl), [race tests](2026-11-29-admission-race.jsonl), [twenty focused repetitions](2026-11-29-admission-repeat.txt), [vet](2026-11-29-admission-vet.txt), [whitespace check](2026-11-29-admission-diff-check.txt), and [stage source/binary hashes](2026-11-29-admission-hashes.json). Successful vet and whitespace outputs are empty. Hashes cover the changed server files and local binary, not every worktree dependency.

## Remaining limits

The policy values are fixed initial defaults, not a production capacity measurement. The TLS quota tests use smaller deterministic policies; the full standalone checks use production-code defaults under modest workloads. Shared NAT/proxy fairness, sustained multi-source overload, registry-pressure availability, proxy trust, transport/TLS handshake admission and deployment tuning remain open. No optimization or new performance result is claimed. There is no new device, Android build, audible alignment, Apple platform or MusicKit evidence.

GitHub `main` was rechecked and remains `04af2f02595cdef076e284f04026164a442701fd`. Local expanded code/workflows have not been published or run on GitHub. Official [gRPC peer context](https://pkg.go.dev/google.golang.org/grpc/peer) and [status code semantics](https://grpc.io/docs/guides/status-codes/) informed address extraction and rejection behavior. The current Apple Music policy review remains recorded in the [clock-stage record](2026-11-29-server-clock.md); no provider behavior or permission changed here.
