# Implementation roadmap

Implementation has begun. The first deterministic in-process demonstration exercises the room actor, clock estimator, and scheduled playback timeline. Generated Go protobuf messages and service stubs are present. An in-memory gRPC integration test exercises three independent streams through queue mutation, prepare, readiness, scheduled start, and reconnect snapshot. A runnable TLS loopback demo exercises the same control path with independent virtual clocks. A standalone TLS gRPC server verifies Ed25519 JWTs; external account sign-in, native apps, and device playback remain future work. Optional PostgreSQL startup checks and explicit migrations are available.

## Current Linux commands

```sh
cd backend
go test ./...
go test -race ./...
go vet ./...
go run ./cmd/simulator
go run ./cmd/simulator -network
go test ./internal/transport -run TestThreeGRPCStreamsSchedule -v
go test ./cmd/participant -run TestThreeSeparateProcessesSynchronize -v
cd .. && ./scripts/generate-proto.sh
./scripts/generate-sql.sh
```

For a local standalone server, create development credentials outside version control, using a new output directory, then pass their paths to the server:

```sh
cd backend
go run ./cmd/devcredentials -out ../.tooling/dev -user local-user
JAMKIT_TLS_CERT_FILE=../.tooling/dev/tls-server.pem \
JAMKIT_TLS_KEY_FILE=../.tooling/dev/tls-server.key \
JAMKIT_JWT_PUBLIC_KEY_FILE=../.tooling/dev/jwt-public.pem \
go run ./cmd/server
```

The utility prints a five-minute token for local testing. Open streams close at token expiry; reconnect with a newly issued token. The server listens on `127.0.0.1:7443` with TLS 1.3 and exposes `GET /healthz` on `127.0.0.1:8081`. The health route confirms process liveness only. The server maps verified JWT subjects to durable accounts when library RPCs are called; it does not provide external account sign-in. Active rooms remain in memory. `GET /readyz` checks database connectivity when configured and explicitly reports demo mode otherwise.

For a separate-process demo, use `-token-out path` with `devcredentials` to write a private token file. Issue one token per user with `-signing-key ../.tooling/dev/jwt-private.pem -user NAME -token-out PATH`. Start `cmd/participant` for the host with `-ca ../.tooling/dev/tls-ca.pem`, `-token-file`, `-user`, `-create`, `-track`, and `-wait-participants 3`; its first JSON line contains an invite code. Start two more participants with their own tokens and `-invite CODE`. The CLI prints clock estimates, preparation, a shared server schedule, and each local timer trigger. Its `-clock-offset`, `-prepare-delay`, and `-drift` flags inject synthetic conditions. The integration test above runs this flow with three separate participant processes and a separate server process using temporary credentials. It exercises control-plane timing, not audio output or network-scale performance.

The headless participant handles preparation asynchronously and cancels obsolete start/preparation timers when it receives a newer generation or pause. It waits for local preparation even when the room has already scheduled or started, and a current playing snapshot can drive catchup after fresh clock probes. TLS tests cover superseded preparation, a slow participant, and a playing reconnect snapshot. It defaults to exiting after one timer demonstration; `-stay-connected` follows later playback until room end or timeout. It does not play audio.

For a paced local load check, run `go run ./cmd/loadtest -ca ../.tooling/dev/tls-ca.pem -signing-key ../.tooling/dev/jwt-private.pem -rooms 2 -participants 4 -operations 100`. The default 50 ms event interval keeps each stream below the development event limit. Results describe the offered workload and loopback fan-out, not server capacity.

The standalone command was started with temporary credentials on Linux, its loopback health route returned `ok`, and it logged completion on shutdown. The server integration test also creates a room over TLS using a signed token. These checks do not validate deployment behind a public load balancer or a complete login flow.

The local Go build cache was inconsistent during initial development, so validation used `GOCACHE=/tmp/jamkit-go-cache` for these commands. The protocol script pins Buf and the Go generators, runs lint, and regenerates Go code; its output was checked for reproducibility. The SQL script pins sqlc and generates pgx access code from migrations and explicit queries. `make proto` and `make sql` are aliases where GNU Make is installed. The initial PostgreSQL migration and rollback were applied successfully to PostgreSQL 17.11; a separate PostgreSQL 17.11 run passed the committed user and preferences test using `JAMKIT_TEST_DATABASE_URL`. Xcode remains unavailable in this Linux environment; the portable Swift toolchain now has separate Linux evidence. Android now has a pinned Gradle/AGP/Kotlin toolchain and local demo app; the [Kotlin transport guide](../android/network/README.md) includes the opt-in actual Go wire test. Also see [Android development](../android/README.md) and the [validation record](validation/2026-11-28-android.md) for exact evidence.

| Stage | Deliverable | Exit gate |
| --- | --- | --- |
| 1. Foundation | Go module, protobuf/Buf generation, PostgreSQL migrations, Docker Compose, config/logging, CI | Reproducible Linux build and protocol generation |
| 2. Room engine | Actor-owned rooms, bounded sessions, permissions, queue, gRPC stream and recovery | Concurrency, backpressure, permission, and race tests pass |
| 3. Sync engine | Clock estimator, scheduled prepare/ready/start, drift policy, simulator | Deterministic three-client headless demo, including reconnect |
| 4. Performance | Load generator, network fault profiles, benchmarks and telemetry | Published measurements with hardware and workload |
| 5. Apple demo client | SwiftUI iOS/macOS shell, AVAudioEngine demo provider, room and diagnostics UI | Xcode build, XCTest, device audio measurements |
| 6. Android demo client | Compose shell, native demo provider, room and diagnostics UI | Android build, JUnit, device audio measurements |
| 7. MusicKit gate | Official API/terms verification, authorization, catalog and provider probes | Written capability and policy decision before enabling sync |
| 8. Production readiness | Security, accessibility, resilience, deployment and final report | Cross-platform validation and reproducible release gate |

## Expected development environments

Linux supports Go, PostgreSQL, protocol generation, simulator, benchmarks, and Android when the SDK is installed. SwiftUI and native Apple Music require macOS and Xcode; Linux cannot validate those builds. Pin tool versions when implementation begins. Format and run relevant tests and static analysis after each stage. Record architecture changes in ADRs.

## PostgreSQL startup and migrations

Set `DATABASE_URL` to a development PostgreSQL database, then run `make migrate` from the repository root (or `go run ./cmd/migrate` from `backend/`). The command applies the embedded SQL migrations in one transaction, records each migration version and checksum, and safely accepts a repeat invocation. Concurrent commands serialize using a PostgreSQL advisory lock. A changed migration checksum or newer database version is an error; add new versioned migrations instead of editing applied SQL.

With `DATABASE_URL` set, the server connects and checks the schema before listening. It refuses an unmigrated database. With no URL, it runs the in-memory demo service. The startup check does not add database operations to playback or clock sampling.

For database integration tests, set `JAMKIT_TEST_DATABASE_URL` to a disposable database whose role may create schemas. Tests create and drop isolated schemas; the server test also applies the non-destructive, idempotent migration to the test database's default schema. The initial down SQL is tested in disposable schemas only. The migration command has no destructive rollback option.

The current workspace additionally validated PostgreSQL 17.11 built from the checksum-verified [official source archive](https://ftp.postgresql.org/pub/source/v17.11/) using the [documented build procedure](https://www.postgresql.org/docs/17/install-make.html), installed under `/tmp/jamkit-postgres`. The test instance accepted only a private Unix socket, and was stopped after the checks.


## Durable personal library

After `make migrate` reaches schema version 2, the standalone TLS server registers `LibraryService` alongside the room service. Use a verified development token to call `GetAccount`, update theme preferences at the returned revision, and manage owned saved-room definitions. A saved definition opens as a new active session using a client opening request ID. Account and saved definitions survive service recreation; active room state does not. [Personal library RPCs](library.md) describes identity fields, retry behavior, quotas, and errors.

Real PostgreSQL tests cover concurrent enrollment, concurrent revision conflicts, owner isolation, quota races, restart persistence, and fresh sessions from saved definitions. `go test ./internal/storage ./internal/transport ./migrations ./cmd/server` runs these when `JAMKIT_TEST_DATABASE_URL` points to a disposable database. The library tests create isolated migrated schemas and use verified JWTs over real gRPC calls; the standalone server test covers TLS registration.


The HTTP and gRPC servers drain concurrently within the five-second shutdown grace period. Remaining connections are force closed at expiry and logged; HTTP handlers inherit the server context. Tests include a blocked HTTP request and blocked RPC drain to verify bounded cleanup. The CI workflow also checks protobuf compatibility against the pull request base or previous push commit when a protocol baseline exists; the local worktree passed Buf breaking checks against `origin/main`.

`make test`, `make race`, and CI use `-count=1` so database integration checks run against the live test instance rather than a cached test result. The [durable library validation record](validation/2026-11-28-library.md) contains the latest raw results.


## Elapsed clocks and recovery

The first-party Go network clients now request elapsed mode. A full snapshot establishes clock/session identities and a shared sequence baseline; `RecoveryComplete` closes that recovery batch before live actions. The participant then obtains five fresh matching exchanges before arming playback. It periodically resamples while waiting, ages uncertainty, rejects wrong identities/sequence gaps, and invalidates pending starts on a detected wall/elapsed discontinuity. The headless participant retries transient stream failures with bounded backoff and obtains a fresh snapshot and clock samples for each attempt.

The TLS loopback demo also uses elapsed counters and takes fresh clock samples after reconnect. Existing Unix clock/playback fields are compatibility projections and diagnostic output; they no longer drive first-party timers. Server UTC metadata and JWT validation remain separate from scheduling. Host suspend behavior, adaptive lead time, network-change callbacks, native reconnect, and device audio still require implementation or validation. See [ADR 0013](adr/0013-elapsed-clock-and-snapshot-recovery.md).

## Participant reconnect

`-reconnect-attempts` defaults to 8 (range 0–32). Reconnects stay within `-timeout`, preserve the room, and emit `reconnecting`/`recovered` JSON events. Connection takeover, removal, unknown room, and unchanged expired credentials stop the client. The private token file is reread on every attempt; externally replace it before expiry to supply new credentials. No token issuer or refresh service is added.

A lost queue reply is reconciled from the snapshot. Existing playback and pauses remain authoritative. If a pending mutation has no provable outcome, the participant stops with an uncertainty error; inspect the room before issuing a new command. A removed confirmed demo queue item is not re-added. `-stay-connected` keeps following later playback changes until room end or the overall deadline.

Regression checks: `go test -race -count=1 ./cmd/participant ./internal/transport ./internal/room`. These cover injected TLS stream failures, ambiguous mutations, terminal statuses, bounded retries/sends/queues, delayed recovery completion, and observation-time drift. See [ADR 0014](adr/0014-participant-reconnect-and-observed-drift.md).

## Demo track completion

For a finite headless timeline, add `-track-duration 3s -stay-connected` to a host participant with `-track`. The duration is declared demo metadata, not an audio measurement. JSON `ended` reports the final position and completion reason; the room remains open until explicitly ended or expired. The participant with `-stay-connected` remains connected until room end or its overall timeout.

`-auto-advance` opts into the ordered queue and requires `-track-duration` plus `-stay-connected`. Additional demo entries need known `duration_millis`. Playback selects entries by queue ID so the same track can appear more than once. Advancement uses a new prepare/ready/schedule cycle; it stops at an unsupported provider, unknown duration, no participants, exhausted queue, or a next preparation with zero readiness. External providers and MusicKit autoplay are not enabled. See [ADR 0015](adr/0015-demo-track-completion-and-queue-advance.md).

Android debug room connection now uses this server and verified identity. See the [Android walkthrough](../android/README.md#local-development-room-connection). New development TLS certificates use ECDSA P-256 for native-provider compatibility; JWT signing remains Ed25519. Older local TLS credentials should be regenerated into a fresh output directory, with server paths updated. The utility deliberately refuses overwrites.


## Server clock discontinuities

The standalone server checks wall versus monotonic progress at RPC boundaries, readiness and every 100 ms while running. Divergence over 250 ms or backward elapsed progress latches failure, cancels active rooms, immediately closes gRPC and returns `server clock discontinuity; restart required`. The process exits nonzero. An operator or external supervisor must restart it; this repository does not configure automatic restarts. All active room IDs and invitations are lost. Saved definitions remain durable and can be reopened as fresh active sessions.

A wall-clock step can conservatively cause the same shutdown. The detector cannot recall packets already sent or prove host suspend behavior. Preserve uncertainty for interrupted mutations. Physical suspend, supervisor restart and client recovery still need deployment/device validation. See [ADR 0024](adr/0024-server-clock-discontinuity-shutdown.md).


## Shared RPC admission

The standalone server enforces one shared IP/account admission policy for both room and library RPCs. IPs have a 120-admission burst, 60 admissions/second refill and 64 concurrent handlers. Verified subjects have a 40-admission burst, 20 admissions/second refill and eight concurrent handlers. A long-lived stream holds one slot. The local example with two rooms and four participants remains within these limits; a larger load generator run from one IP can hit the IP cap before the global 512-stream ceiling. Rate/concurrency/table pressure returns `ResourceExhausted`; pace workloads and use explicit bounded recovery instead of immediate mutation replay.

These initial fixed defaults are not a production capacity result. Forwarding headers are ignored, so a TCP proxy shares its socket IP budget. Each bounded registry can reject new keys until inactive entries expire. [ADR 0025](adr/0025-shared-rpc-admission.md) specifies accounting, cleanup and deployment limits.


## Swift client foundation

`make proto-swift` builds pinned Swift generators and regenerates public message/client declarations from the root schemas. `make test-swift` builds a bounded Go binary fixture and runs XCTest, including serialization interoperability. Swift caches/configuration stay under `.tooling/`. See [apple/README.md](../apple/README.md) for toolchains and the current implementation boundary. The new Linux CI workflow is configured locally; no remote run or Apple platform result is claimed.

Swift `make test-swift` now includes a real Go TLS fixture as well as binary round trips. The shared Kotlin/Swift fixture uses an ephemeral CA and signed server leaf; opt-in test controls exercise wrong hostname, TLS 1.2, delayed identity and oversized responses. These controls are absent from the standalone server. The [Swift transport record](validation/2026-11-29-swift-transport.md) describes checks and the remaining Apple/native-session gates.


Development credentials now contain a separate public `tls-ca.pem` and signed `tls-server.pem` leaf. Keep `JAMKIT_TLS_CERT_FILE` pointing at the server leaf and use `tls-ca.pem` as the client trust anchor. The JSON output includes `tls_ca_cert`. The development CA private key is discarded after signing, and output must be a newly created private directory; existing directories are rejected and partial credentials are removed if credential creation fails. Earlier credentials should be regenerated in a fresh directory, with server paths, tokens and client-selected CA updated together. No global CA installation is required.
