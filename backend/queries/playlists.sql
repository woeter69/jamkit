-- name: CreatePlaylist :one
INSERT INTO playlists (id, owner_id, name, visibility)
VALUES ($1, $2, $3, $4)
RETURNING id, owner_id, name, visibility, created_at;

-- name: ListPlaylistsByOwner :many
SELECT id, owner_id, name, visibility, created_at
FROM playlists WHERE owner_id = $1 ORDER BY created_at DESC, id;

-- name: AddPlaylistItem :exec
INSERT INTO playlist_items (playlist_id, position, provider, track_id)
VALUES ($1, $2, $3, $4);

-- name: ListPlaylistItems :many
SELECT playlist_id, position, provider, track_id
FROM playlist_items WHERE playlist_id = $1 ORDER BY position;
