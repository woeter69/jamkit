# Implementation roadmap

Implementation has begun. The first deterministic in-process demonstration exercises the room actor, clock estimator, and scheduled playback timeline. Generated Go protobuf messages and service stubs are present. An in-memory gRPC integration test exercises three independent streams through queue mutation, prepare, readiness, scheduled start, and reconnect snapshot. A runnable TLS loopback demo exercises the same control path with independent virtual clocks. A standalone TLS gRPC server verifies Ed25519 JWTs; account login, database wiring, native apps, and device playback remain future work.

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

For a local standalone server, create development credentials outside version control, then pass their paths to the server:

```sh
cd backend
go run ./cmd/devcredentials -out ../.tooling/dev -user local-user
JAMKIT_TLS_CERT_FILE=../.tooling/dev/tls-server.pem \
JAMKIT_TLS_KEY_FILE=../.tooling/dev/tls-server.key \
JAMKIT_JWT_PUBLIC_KEY_FILE=../.tooling/dev/jwt-public.pem \
go run ./cmd/server
```

The utility prints a five-minute token for local testing. The server listens on `127.0.0.1:7443` with TLS 1.3 and exposes `GET /healthz` on `127.0.0.1:8081`. The health route confirms process liveness only. The server does not yet enroll accounts or persist active rooms.

For a separate-process demo, use `-token-out path` with `devcredentials` to write a private token file. Issue one token per user with `-signing-key ../.tooling/dev/jwt-private.pem -user NAME -token-out PATH`. Start `cmd/participant` for the host with `-ca`, `-token-file`, `-user`, `-create`, `-track`, and `-wait-participants 3`; its first JSON line contains an invite code. Start two more participants with their own tokens and `-invite CODE`. The CLI prints clock estimates, preparation, a shared server schedule, and each local timer trigger. Its `-clock-offset`, `-prepare-delay`, and `-drift` flags inject synthetic conditions. The integration test above runs this flow with three separate participant processes and a separate server process using temporary credentials. It exercises control-plane timing, not audio output or network-scale performance.

The standalone command was started with temporary credentials on Linux, its loopback health route returned `ok`, and it logged completion on shutdown. The server integration test also creates a room over TLS using a signed token. These checks do not validate deployment behind a public load balancer or a complete login flow.

The local Go build cache was inconsistent during initial development, so validation used `GOCACHE=/tmp/jamkit-go-cache` for these commands. The protocol script pins Buf and the Go generators, runs lint, and regenerates Go code; its output was checked for reproducibility. The SQL script pins sqlc and generates pgx access code from migrations and explicit queries. `make proto` and `make sql` are aliases where GNU Make is installed. The initial PostgreSQL migration and rollback were applied successfully to PostgreSQL 17.11; a separate PostgreSQL 17.11 run passed the committed user and preferences test using `JAMKIT_TEST_DATABASE_URL`. Swift and Android tooling have not been validated in this environment.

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
