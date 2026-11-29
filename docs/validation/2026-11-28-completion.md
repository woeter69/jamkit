# Demo track completion validation — 2026-11-28

Environment: Linux amd64, Go `go1.27.4-X:nodwarf5`, private PostgreSQL 17.11 over `/tmp/jamkit-postgres-socket`. Writable Go caches were under `/tmp`. GitHub main remained `04af2f02595cdef076e284f04026164a442701fd` when checked with `git ls-remote`; existing local work was preserved.

Scope: [ADR 0015](../adr/0015-demo-track-completion-and-queue-advance.md). This stage implements declared demo durations, selecting queue entries, elapsed completion deadlines, an `Ended` track state, and explicit queue advancement. It is a control-path implementation; it plays no audio.

## Checks

| Command/check | Result |
| --- | --- |
| `make migrate` | Schema version 2 confirmed; no schema migration was needed for in-memory playback metadata. |
| `make test` with `JAMKIT_TEST_DATABASE_URL` | Passed fresh; [raw output](2026-11-28-completion-test.txt). |
| `make race` with `JAMKIT_TEST_DATABASE_URL` | Passed fresh; [raw output](2026-11-28-completion-race.txt). |
| `make vet` | Passed. |
| Targeted room/playback/queue race checks repeated five times | Passed during implementation. |
| Targeted actor/transport/client checks repeated three times | Passed during implementation; final full runs include the subsequently added validation tests. |
| `make demo` | Deterministic virtual-clock demonstration passed. |
| `go -C backend run ./cmd/simulator -network` | TLS loopback control demonstration passed; [raw output](2026-11-28-completion-network.json). |
| Buf lint and breaking against fetched `origin/main` | Passed; new fields and enum values are additive. |
| Buf regeneration and SHA-256 comparison | All generated Go files reproduced exactly. |
| `git diff --check` | Passed. |

PostgreSQL was started only on its private Unix socket, used for the full test/race runs, and stopped after validation. No external database was changed. The full suite includes existing library, migration, persistence, shutdown, reconnect, clock, separate-process, and load-generator checks.

## Regression coverage

- Declared durations are bounded to 24 hours, zero explicitly means unknown, and non-demo providers cannot declare demo durations.
- The selected queue entry carries provider/duration/identity into prepare, schedule, live playback, and recovery snapshots. Two entries for the same catalog ID advance independently.
- Natural completion freezes position at duration, consumes the exact entry, and optionally starts a fresh preparation generation. Queue exhaustion retains a usable room in `Ended`.
- Pause/resume retains the frozen position and duration. Seek clamps to duration, replaces preparation/deadlines, and schedules the remaining time. Early and canceled end timers cannot end a newer timeline.
- Unsupported or unknown-duration heads are not skipped. No participants stop advancement. A next preparation with zero readiness pauses with failure instead of skipping.
- Removed playing entries cannot reuse their IDs until selection changes/ends; completion cannot consume a replacement or another entry.
- Queue selection applies playback permission checks. Unsupported/unknown-duration automatic selections do not change room version or playback generation.
- Empty play from `Ended` replays at zero without restoring a consumed queue binding or automatically advancing. Pause/seek from `Ended` are rejected.
- A gRPC client validates both completions and recovers the final `Ended` snapshot/completion barrier. A real JWT-authenticated TLS participant follows its timer trigger through a finite demo track completion.
- Client bindings reject negative/oversized durations, positions beyond duration, unsupported automatic-advance states, and incomplete `Ended` positions. CLI validation rejects invalid duration/advance combinations. Reconnect reconciliation rejects a queue entry with changed declared duration.

## Limits

Duration is caller-declared demo metadata, not verified catalog or measured audio data. Unknown-duration legacy selections retain no automatic end deadline. These checks do not establish provider timing, real suspend/network-change behavior, packet-level fault tolerance, load capacity, audible alignment, native builds, GitHub CI execution, or permission/capability for MusicKit. Race instrumentation covers the test binary; existing subprocess helper binaries use ordinary `go build`. Shuffle/repeat/previous/next controls, native apps, provider contracts, and production readiness remain unfinished.
