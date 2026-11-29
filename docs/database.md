# Persistent data plan

PostgreSQL currently persists accounts, theme preferences, and saved room definitions through verified-JWT RPCs. The schema also defines playlists, playlist items, session/listening history, and devices; their RPCs and workers remain planned. Invitation audit persistence is still a design target. Active participants, queue, playback timeline, clock samples, readiness, connection state, and pending commands remain in memory.

Use versioned SQL migrations, explicit SQL in `backend/queries`, pgx connections, and sqlc-generated query methods. Account, credential, device, and playlist mutations commit before success is returned. Noncritical history uses bounded asynchronous workers with documented drop or retry behavior; history queue overflow must not slow playback. Do not use an ORM or query PostgreSQL for every tick.

The initial migration and queries now generate `backend/internal/storage/db` with sqlc v1.31.1. `storage.Open` creates and pings a pgx pool. A PostgreSQL integration test creates its own schema, applies the migration, commits a user and preferences, and reads the user through a separate connection. The test requires `JAMKIT_TEST_DATABASE_URL`; CI provisions an ephemeral PostgreSQL service. The runtime server now wires the store into `LibraryService` when `DATABASE_URL` is configured. Active room state remains in memory.

## Draft entities

| Entity | Key fields | Durability |
| --- | --- | --- |
| users | id, identity provider subject, created_at | transactional |
| preferences | user_id, settings, updated_at | transactional |
| playlists | id, owner_id, name, visibility | transactional |
| playlist_items | playlist_id, position, provider, track_id | transactional |
| saved_rooms | id, owner_id, name, settings, last_opened_at | transactional |
| session_history | room_id, user_id, joined_at, left_at | asynchronous |
| listening_history | user_id, room_id, provider, track_id, started_at | asynchronous |
| devices | id, user_id, platform, registered_at, revoked_at | transactional |

Foreign keys, unique constraints, and retention rules will be set in migrations. No secret signing key is stored in a repository or ordinary history row. On restart, active rooms and schedules disappear; saved room definitions alone do not imply continuity of playback.

## Migration execution

`cmd/migrate` applies embedded SQL using a transaction-scoped advisory lock and records version/checksum metadata in `app_schema_migrations`. The standalone server checks this metadata at startup when `DATABASE_URL` is configured. `/readyz` checks the database connection; `/healthz` remains process liveness. The verified-JWT `LibraryService` now exposes durable accounts, revisioned theme preferences, and owned saved-room definitions. Its details are in [personal library RPCs](library.md). Playlists/device RPCs and history workers remain pending. See [ADR 0011](adr/0011-explicit-database-migrations.md).


## Personal mutations and schema version 2

Migration 000002 adds positive revisions to preferences and saved rooms, plus an owner index. The runner validates all historical checksums and supports upgrading version 1 in place. Concurrent personal mutations serialize on the user row; saved-room inserts check the 64-definition quota in the same transaction. Explicit SQL owner predicates and revision conditions protect fetch/edit/delete operations. The store commits before acknowledging success.

Saved definitions contain a name and collaborative-playback mode. Opening creates a new in-memory room. The current open RPC does not update `last_opened_at` or persist active state. The opening retry cache is bounded, in memory, and separate from durable definitions.
