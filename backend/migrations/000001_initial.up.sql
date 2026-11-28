CREATE TABLE users (
    id uuid PRIMARY KEY,
    identity_subject text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE preferences (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE playlists (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES users(id),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 160),
    visibility text NOT NULL CHECK (visibility IN ('private', 'shared')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE playlist_items (
    playlist_id uuid NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    provider text NOT NULL,
    track_id text NOT NULL,
    PRIMARY KEY (playlist_id, position)
);

CREATE TABLE saved_rooms (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES users(id),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 160),
    settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    last_opened_at timestamptz
);

CREATE TABLE session_history (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    room_id uuid NOT NULL,
    user_id uuid NOT NULL REFERENCES users(id),
    joined_at timestamptz NOT NULL,
    left_at timestamptz,
    CHECK (left_at IS NULL OR left_at >= joined_at)
);

CREATE TABLE listening_history (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id),
    room_id uuid NOT NULL,
    provider text NOT NULL,
    track_id text NOT NULL,
    started_at timestamptz NOT NULL
);

CREATE TABLE devices (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform text NOT NULL CHECK (platform IN ('ios', 'macos', 'android')),
    registered_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz
);

CREATE INDEX session_history_user_joined_idx ON session_history(user_id, joined_at DESC);
CREATE INDEX listening_history_user_started_idx ON listening_history(user_id, started_at DESC);
CREATE INDEX devices_active_user_idx ON devices(user_id) WHERE revoked_at IS NULL;
