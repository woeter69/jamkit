-- name: InsertSessionHistory :exec
INSERT INTO session_history (room_id, user_id, joined_at, left_at)
VALUES ($1, $2, $3, $4);

-- name: InsertListeningHistory :exec
INSERT INTO listening_history (user_id, room_id, provider, track_id, started_at)
VALUES ($1, $2, $3, $4, $5);
