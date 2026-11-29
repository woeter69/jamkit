-- name: EnsureUser :one
INSERT INTO users (id, identity_subject) VALUES ($1, $2)
ON CONFLICT (identity_subject) DO UPDATE SET identity_subject = EXCLUDED.identity_subject
RETURNING id, identity_subject, created_at;

-- name: EnsurePreferences :one
INSERT INTO preferences (user_id) VALUES ($1)
ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
RETURNING user_id, settings, updated_at, revision;

-- name: UpdatePreferences :one
UPDATE preferences SET settings = $2, revision = revision + 1, updated_at = clock_timestamp()
WHERE user_id = $1 AND revision = $3
RETURNING user_id, settings, updated_at, revision;

-- name: CountSavedRoomsByOwner :one
SELECT count(*) FROM saved_rooms WHERE owner_id = $1;

-- name: CreateSavedRoom :one
INSERT INTO saved_rooms (id, owner_id, name, settings)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO NOTHING
RETURNING id, owner_id, name, settings, last_opened_at, revision;

-- name: GetOwnedSavedRoom :one
SELECT id, owner_id, name, settings, last_opened_at, revision
FROM saved_rooms WHERE id = $1 AND owner_id = $2;

-- name: ListOwnedSavedRooms :many
SELECT id, owner_id, name, settings, last_opened_at, revision
FROM saved_rooms WHERE owner_id = $1 ORDER BY id LIMIT 64;

-- name: UpdateOwnedSavedRoom :one
UPDATE saved_rooms SET name = $3, settings = $4, revision = revision + 1
WHERE id = $1 AND owner_id = $2 AND revision = $5
RETURNING id, owner_id, name, settings, last_opened_at, revision;

-- name: DeleteOwnedSavedRoom :execrows
DELETE FROM saved_rooms WHERE id = $1 AND owner_id = $2 AND revision = $3;
