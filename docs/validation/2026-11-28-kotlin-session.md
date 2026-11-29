# Kotlin room-session validation — 2026-11-28

Latest artifact update: [native sync-core validation](2026-11-28-native-sync.md) contains current APK checksums and tests. Earlier artifacts below identify their own stage.

## Scope

Native-independent Kotlin room state/recovery and command ownership, plus opt-in Go stream command confirmations. See [ADR 0018](../adr/0018-kotlin-room-session-and-command-confirmations.md). The app compiles this model; the Jam screen and audio provider are not wired to it yet.

GitHub `main` was checked and is still `04af2f02595cdef076e284f04026164a442701fd`, matching local HEAD. Existing uncommitted implementation was preserved.

## Kotlin checks

Using the environment and ephemeral Go fixture from the [transport record](2026-11-28-kotlin-transport.md):

```sh
export JAMKIT_GO_FIXTURE="$PWD/.tooling/jamkit-android-fixture"
android/gradlew -p android :network:test :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:testDebugUnitTest :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

The fixture was rebuilt from the current Go source before testing. It uses loopback and ephemeral TLS/JWT credentials; no external service is contacted. The fixture executable is included in Gradle test inputs.

**BUILD SUCCESSFUL. All 38 network/session tests passed, with zero skipped tests.** The five [audio/catalog JVM tests](2026-11-28-session-audio.xml) also passed. App lint reported **0 errors and 12 warnings**; [lint details](2026-11-28-session-lint.json). Existing dependency/configuration and test-only certificate-helper deprecation warnings remain. Debug, connected-test, and unsigned release APKs were produced; [artifact checksums](2026-11-28-session-artifacts.json) and [build log](2026-11-28-session-android-build.txt).

| Suite | Tests |
| --- | ---: |
| [AccessTokensTest](2026-11-28-session-AccessTokensTest.xml) | 4 |
| [GoInteropTest](2026-11-28-session-GoInteropTest.xml) | 1 |
| [JamRpcClientTest](2026-11-28-session-JamRpcClientTest.xml) | 9 |
| [RoomReplicaTest](2026-11-28-session-RoomReplicaTest.xml) | 7 |
| [RoomSessionTest](2026-11-28-session-RoomSessionTest.xml) | 17 |


### Assertion coverage

- **7 replica tests:** initial snapshot/boundary gating; matching envelopes and playback epochs; shared sequence gaps, duplicates and unsigned ordering; private messages not moving the shared cursor; rejection of shared events before recovery; presence/queue/host/preparation/schedule/end transitions; invalid playback bounds and older generations not rolling back current playback.
- **17 session tests:** command gating/stamping and one pending command; acknowledgements before and after shared catchup; matching versus unrelated errors; disconnect ambiguity with no replay; known acceptance surviving disconnect before catchup; recovery refusing to predate a confirmed command; fresh-epoch recovery with a reset cursor; gaps forcing recovery; terminal authentication errors; flapping exhausting a total retry budget; recovery/silence/command deadlines; bounded output queues; stream cleanup on cancellation and room end; signal/mutation separation; stale acknowledgement rejection; close interrupting backoff and single-use enforcement; capped jitter bounds.
- **14 existing transport tests:** credentials, TLS 1.3/trust/hostname checks, deadlines, inbound message bounds, Flow/channel cancellation and no automatic mutation retry. The actual Kotlin-to-Go check now also runs `RoomSession`, submits a permission change, and waits for both its correlated confirmation and updated shared state.

Tests for timers/retries use the coroutine test scheduler and an injected monotonic clock. They establish deterministic control behavior, not measured network or audio latency. The actual Go check uses real loopback TLS and a real server process. The five existing original-audio JVM tests remain separate.

## Go and protocol checks

Fresh commands from `backend/`, with `GOCACHE=/tmp/jamkit-go-cache`, `GOMODCACHE=/tmp/jamkit-go-mod`, and both `DATABASE_URL` and `JAMKIT_TEST_DATABASE_URL` pointing to the owned PostgreSQL 17.11 test instance over its private Unix socket:

```sh
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./... ./internal/transport/testdata/androidfixture
```

All passed. PostgreSQL was started for this run and stopped afterward. No external database was changed. [Full test output](2026-11-28-session-go-tests.txt), [race output](2026-11-28-session-go-race.txt), [vet output](2026-11-28-session-go-vet.txt).

The new Go transport test verifies both legacy and opt-in streams, result correlation to the actor's shared sequence/version, private identity/envelope fields, successful no-op confirmation, and rejection without success confirmation. Other backend tests exercise the existing controls, authorization, stream fencing, storage and lifecycle paths. The race command instruments test binaries; existing helper subprocesses built using ordinary `go build` are not themselves race-instrumented.

Buf lint and breaking checks against local HEAD passed. Go generation was forced again and all eight generated Go files matched their prior SHA-256 hashes: [generation record](2026-11-28-session-go-generation.json). The Kotlin protocol module regenerated and compiled the additive schema changes. A final forced regeneration reproduced all ten Kotlin/Java-lite generated files exactly: [generation hashes](2026-11-28-session-kotlin-generation.json). No existing wire field numbers or enum values changed.

## Design corrections during this stage

A command with a received acceptance must retain that known outcome when a disconnect interrupts catchup. A later snapshot from the same epoch must reach that acceptance's cursor/version before commands resume. Tests now cover both conditions; the final session does not silently downgrade a known acceptance to uncertainty or permit a stale snapshot to erase it. A genuinely lost result remains uncertain and is never replayed.

Preparation events also needed the automatic-advance flag to reconstruct current state faithfully. `TrackPrepare.auto_advance` was added and is checked in both the Go duration/advancement transport test and the Kotlin replica transition test.

## Open gates

Android TLS-provider initialization, sign-in/token provisioning, persistent credential storage, native connection/room UI, native audio/clock integration, platform network-change behavior and physical audio validation remain unfinished. StateFlow is a current-state API and may conflate events; `latestPrivateEvent` must not be treated as a lossless synchronization stream. No synchronized native playback is enabled by this model.

The prior emulator startup/instrumentation failures remain open. No device or accelerated runner is available. This stage did not rerun connected tests or establish visual approval, audible output, output timing or Android TLS behavior. The release APK is unsigned. The updated CI workflow has not been run on GitHub. This record is not a full-product completion claim.
