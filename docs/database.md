# Persistent data plan

PostgreSQL stores durable user accounts, preferences, persistent playlists and playlist items, saved room metadata, session history, listening history, device registrations, and invitation audit metadata where needed. Active participants, queue, playback timeline, clock samples, readiness, connection state, and pending commands remain in memory.

Use versioned SQL migrations, explicit SQL in `backend/queries`, pgx connections, and sqlc-generated query methods. Account, credential, device, and playlist mutations commit before success is returned. Noncritical history uses bounded asynchronous workers with documented drop or retry behavior; history queue overflow must not slow playback. Do not use an ORM or query PostgreSQL for every tick.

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
