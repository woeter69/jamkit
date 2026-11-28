# Network protocol definition

## Service

`JamService` exposes unary `CreateRoom`, `JoinRoom`, and `GetRoomState`, plus bidirectional streaming `Connect`. Shared versioned Protocol Buffers define the service and event envelopes. Buf will lint, check breaking changes, and generate Go, Swift, and Kotlin code with native plugins.

The first Go implementation includes a demo gRPC server, a standalone JWT-verified TLS server, and generated Go stubs. Demo identity comes from `x-demo-user` metadata plus one shared bearer token; the runnable demo uses an ephemeral certificate and TLS on loopback, but that shared token does not prevent impersonation. The standalone server derives identity from a verified Ed25519 JWT subject and ignores `x-demo-user`. Integration tests cover invitation checks, queue addition, preparation, readiness, a common scheduled timestamp, the `Playing` transition, a targeted drift assessment, a clean reconnect, TLS authentication, and graceful shutdown. A reconnect receives a full room snapshot containing queue and playback state. Retained event replay, interrupted connection takeover, account login, and exponential backoff remain unimplemented.

## Envelope fields

Client events carry request ID, authenticated session identity, expected state version where mutation requires it, and oneof payload. Server events carry room event sequence, resulting state version, server timestamp, and oneof payload. Message types cover hello/reconnect, snapshot, presence, queue mutation and snapshot, prepare, readiness, scheduled play, playback state, clock probe/reply, drift report, host transfer, permissions, leave/end, heartbeat, and structured error.

## Stream behavior

- Authenticate before room access. Bind the stream to a room and participant. The first event is a connection hello with last seen sequence.
- A request ID is idempotent within a bounded room/session window. Duplicate mutation returns the original outcome or explicit duplicate response.
- Reject stale state versions for mutations requiring fresh state. Send a snapshot to recover rather than applying an old command.
- Sequence numbers are monotonic per active room lifetime. A reconnect replays retained events only when contiguous history is available; otherwise it sends a full snapshot.
- Heartbeats detect dead connections. Reconnect uses exponential backoff with jitter and a cap. Clock estimation restarts after reconnect or network change.
- Enforce maximum message bytes, rate limits, bounded queues, deadlines, and a single writer per stream. Transport flow control cannot be allowed to block the room actor.

## Compatibility

Protocol package starts at `appljamkit.v1`. New fields are additive; field numbers are never reused. Buf breaking checks gate schema changes. State semantics and error codes receive written tests before client rollout.
