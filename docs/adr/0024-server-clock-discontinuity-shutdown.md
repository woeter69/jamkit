# ADR 0024: Stop the server after a clock discontinuity

Status: Accepted; implemented for the standalone server. Physical suspend and supervised restart validation remain open.

## Context

Room scheduling uses one process-local Go monotonic clock. On some platforms that clock stops during sleep. Continuing the old timeline after a discontinuity can preserve misleading schedules and legacy wall projections. Active rooms are already intentionally lost on process restart.

## Decision

- Sample wall and elapsed progress from the same `time.Now()` reading. Reuse the software guard's 250 ms difference threshold and backward-elapsed detection. A wall adjustment can trigger the guard conservatively. This is detection of divergent progress, not proof that the host slept.
- Latch a detected failure for the server lifetime. Check at unary admission and completion, stream admission, before sends and before/after receives, and readiness. A 100 ms ticker checks idle connections too. Sampling is serialized; failed clocks cannot recover in place.
- Cancel the server context and immediately stop gRPC on a latched failure. End active room actors and connections; shut down HTTP with the existing bounded cleanup. Return a clock-discontinuity error, producing a nonzero standalone process exit. Ordinary signal shutdown retains its existing graceful drain.
- Require an external restart. A newly started server obtains a new clock identity, and newly opened rooms obtain fresh room/session identities. Saved definitions remain in PostgreSQL. This stage does not add a supervisor or rotate service generations within a live process.

## Consequences and limits

A false positive ends all active rooms and interrupts library requests as well. This conservative availability tradeoff keeps one immutable timeline per process. Clients must reopen or create active rooms after restart; retrying an old room does not restore it. A request may have been applied before a failed completion check or connection loss; clients must preserve uncertain outcomes and avoid blind mutation replay.

Checks cannot recall messages already sent, fence every instruction in flight, or guarantee a wall-clock detection bound while the process is suspended or unscheduled. Gradual wall slews and sleep on platforms whose wall and elapsed clocks advance together need not trigger this guard. The ticker interval and threshold require deployment evidence. Tests inject timing changes, exercise real TLS stream termination, and verify fresh identities on a replacement server instance; they do not suspend the host or test process supervision.

## Sources

- [Go monotonic clock semantics](https://pkg.go.dev/time#hdr-Monotonic_Clocks), reviewed 2026-11-29.
- [ADR 0013](0013-elapsed-clock-and-snapshot-recovery.md): elapsed clock and session boundaries.
- [Validation record](../validation/2026-11-29-server-clock.md).
