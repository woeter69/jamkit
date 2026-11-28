-- name: CreateUser :one
INSERT INTO users (id, identity_subject) VALUES ($1, $2)
RETURNING id, identity_subject, created_at;

-- name: GetUserBySubject :one
SELECT id, identity_subject, created_at FROM users WHERE identity_subject = $1;

-- name: UpsertPreferences :one
INSERT INTO preferences (user_id, settings) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET settings = EXCLUDED.settings, updated_at = now()
RETURNING user_id, settings, updated_at;
