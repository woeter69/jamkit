-- name: RegisterDevice :one
INSERT INTO devices (id, user_id, platform)
VALUES ($1, $2, $3)
RETURNING id, user_id, platform, registered_at, revoked_at;

-- name: RevokeDevice :execrows
UPDATE devices SET revoked_at = now()
WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;
