# ADR 0009: Clock identity, stream recovery, and playback transitions

Status: Accepted design target; refines ADR 0002. Implementation is incremental; see docs/status.md for verified coverage. No implementation or platform validation is claimed.

Context: A wall-clock playback timeline can jump when system time changes. Replaying historical playback messages can execute superseded actions. A sequence shared by room broadcasts and private responses leaves ambiguous replay gaps. Room buffering and participant buffering require different recovery behavior.

Decision:

- Use elapsed monotonic server time with an explicit clock ID. Use a separate random active room session ID. UTC remains log/history metadata. End affected sessions on a detected clock discontinuity; server suspend behavior remains a deployment validation gate.
- Sequence shared room events only. Snapshots identify the sequence they cover; private replies do not advance the replay cursor.
- Recover through an actor-ordered boundary. Replay rebuilds state without provider side effects. Reconcile only the latest generation after the boundary, local preparation, and fresh clock estimation.
- Separate playback generation from room state version. Playback mutations supersede timers and readiness; unrelated room mutations do not.
- Keep buffering and failure on participants. With zero ready participants at the deadline, pause with a failure. With at least one ready participant, schedule and allow the others to catch up.

Consequences: Protocol definitions need explicit identity, generation, and recovery fields. Clients need a recovery mode and timer cancellation guards. The simulator must cover clock discontinuity, stale callbacks, and recovery interleavings before native clients begin. The transition table and detailed recovery rules live in [synchronization](../synchronization.md) and [protocol](../protocol.md).

Sources reviewed on 2026-11-27:

- [Go time documentation](https://pkg.go.dev/time#hdr-Monotonic_Clocks).
- [RFC 5905 section 8](https://www.rfc-editor.org/rfc/rfc5905.html#section-8).
- [gRPC core concepts](https://grpc.io/docs/what-is-grpc/core-concepts/).
- [etcd watch guarantees](https://etcd.io/docs/v3.6/learning/api_guarantees/#watch-apis).

These sources describe clock and transport behavior. The recovery barrier, generation rules, and readiness policy are project design choices that require validation.
