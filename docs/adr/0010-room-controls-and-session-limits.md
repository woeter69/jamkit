# ADR 0010: Room controls, connection fencing, and development limits

Status: Accepted and implemented for the headless Go service. Partially implements ADR 0009.

Context: The first server could schedule with zero ready participants and rejected reconnects while the previous stream was still present. It lacked pause, seek, and room administration. Slow-client eviction could leave other participants with a stale presence list. Unbounded stream handlers and admitted identity records allowed resource growth beyond the actor limits.

Decision:

- Track playback generation separately from room state version. Pause and seek supersede timers and readiness; resume prepares at the frozen position. Queue and presence changes preserve playback generation.
- Capture the required participant set at preparation. Departures shrink it, and late joins do not extend it. A readiness deadline with zero ready participants pauses with an explicit failure; otherwise ready participants can proceed.
- Give each attached connection an actor-issued session number and close signal with a reason. Replacement closes the old connection and rejects its commands and cleanup. The handler monitors closure even when the first snapshot is blocked by gRPC flow control.
- Scope deduplication to participant and request ID, and check it before state freshness. Duplicate replies do not reapply a mutation within the bounded window.
- Enforce host-only transfer, permission changes, removal, and ending. Removal revokes admission; a new invite join can authorize the participant again. Ending closes the actor and invalidates the invitation.
- Announce slow-client departures as shared events. Private replies consume no room sequence. Capture the clock reply send timestamp in the single writer immediately before sending.
- Bound each service to 128 rooms, 512 stream handlers, and 128 admitted identities per room. Keep the default 32 connected participants per room. Allow five seconds for a connection hello, a burst of 64 inbound events, and a refill of 32 events/second. End verified streams at access-token expiry.
- Pace the load generator at 50 ms between requests by default. Report that pacing; zero interval explicitly tests overload.

Consequences: These limits protect the development service and are not a capacity measurement. Production per-account/IP quotas, audit persistence, token refresh/revocation, full reconnect barriers, monotonic wire time, and native provider reconciliation remain separate gates. The CLI is a single-schedule timer demo and cannot establish audible alignment.

Validation lives in actor lifecycle tests, gRPC lifecycle tests, a blocked-snapshot takeover test, token-expiry/flood/capacity tests, and the separate-process participant/load tests. See [implementation status](../status.md) for the current validation environment.
