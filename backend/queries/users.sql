-- name: CreateUser :one
INSERT INTO users (id, identity_subject) VALUES ($1, $2)
RETURNING id, identity_subject, created_at;

-- name: GetUserBySubject :one
SELECT id, identity_subject, created_at FROM users WHERE identity_subject = $1;
