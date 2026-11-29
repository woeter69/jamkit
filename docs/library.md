# Personal library RPCs

`appljamkit.v1.LibraryService` is available on the same TLS gRPC endpoint as `JamService`. Its contract is [library.proto](../protocol/appljamkit/v1/library.proto). The standalone server requires a verified JWT for every operation and a configured, migrated PostgreSQL database. The shared-token loopback demo cannot enable durable data. Without `DATABASE_URL`, authenticated library calls return `FailedPrecondition` with an unavailable reason.

## Account identity and preferences

`GetAccount` transactionally provisions a stable database account and default preferences for the already verified JWT subject. It does not sign in a user or issue credentials. The returned account UUID identifies durable records. `participant_id` is the identity used in room stream hellos and room snapshots; it can differ from the account UUID. The service ignores client-supplied identity headers when verifying JWTs.

Preferences currently contain a typed theme: system, light, or dark. `UpdatePreferences` requires the current positive `preferences_revision`; a successful edit increments it. An unspecified or unknown theme is invalid. Concurrent edits using the same revision allow one success and return `Aborted` to the others. Fetch the current account before reconciling another edit.

## Saved room definitions

| RPC | Behavior |
| --- | --- |
| `SaveRoom` | Create with a client-generated UUID and expected revision zero. Edit using the current positive revision. The definition contains a nonblank name of at most 160 UTF-8 bytes and collaborative-playback mode. |
| `GetSavedRoom` | Return an owned definition. Foreign and missing IDs both return `NotFound`. |
| `ListSavedRooms` | Return at most 64 owned definitions, ordered by UUID. Each account is limited to 64 definitions. |
| `DeleteSavedRoom` | Delete an owned definition at its current positive revision. A stale revision returns `Aborted`. Already opened rooms continue independently. |
| `OpenSavedRoom` | Read an owned definition and create a fresh active room and invite. Require a new client request ID for each intended opening. |

A create retry with the same saved UUID returns the existing definition if its content still matches. A conflicting create returns `Aborted`. Update and delete retries after an ambiguous response require a fetch to determine the current revision or absence; they never overwrite a newer edit.

Opening retries reuse the same request ID, which must be 1–64 UTF-8 bytes without a NUL. For ten minutes within the service lifetime, the same request returns the original room/invite, including after that room has ended; it does not reopen the ended room. A different definition with the same request ID returns `Aborted`. Use a new request ID to open a new session intentionally. The service retains at most 1,024 opening outcomes and rejects new openings when the retry window is full. These outcomes and all active rooms disappear on service restart.

The saved definition's ID is never reused as an active room ID. Reopening does not restore queue, participants, playback position, schedules, or readiness. Saved templates and preferences survive server/pool recreation; active room state remains in memory.

## Error and resource behavior

All library operations have a three-second maximum execution deadline, bounded by any shorter client deadline, and share a 64-call concurrency cap. A committed durable mutation is required before returning success. Database failures return a sanitized `Unavailable` (a cached opening retry can return its original outcome without a database read); client cancellation and deadlines retain their corresponding gRPC statuses. Invalid UUIDs, revisions, names, and themes return `InvalidArgument`. Quotas and capacity limits return `ResourceExhausted`.

The current RPCs do not expose arbitrary user IDs or owner IDs as authorization inputs. The verified identity determines every owner predicate. Account enrollment with an external provider, token refresh/revocation, playlists/device RPCs, and persisted history remain separate implementation gates.

## Database setup

Set `DATABASE_URL`, then run `make migrate`. Schema version 2 adds preference and saved-room revisions without changing migration 000001 or replacing existing settings. The server refuses missing, unsupported, or checksum-mismatched schema metadata. [ADR 0012](adr/0012-durable-personal-library.md) records the design and validation scope.
