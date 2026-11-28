-- name: SaveRoom :one
INSERT INTO saved_rooms (id, owner_id, name, settings, last_opened_at)
VALUES ($1, $2, $3, $4, now())
RETURNING id, owner_id, name, settings, last_opened_at;

-- name: GetSavedRoom :one
SELECT id, owner_id, name, settings, last_opened_at
FROM saved_rooms WHERE id = $1;

-- name: InsertSessionHistory :exec
INSERT INTO session_history (room_id, user_id, joined_at, left_at)
VALUES ($1, $2, $3, $4);

-- name: InsertListeningHistory :exec
INSERT INTO listening_history (user_id, room_id, provider, track_id, started_at)
VALUES ($1, $2, $3, $4, $5);
