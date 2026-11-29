ALTER TABLE preferences ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);
ALTER TABLE saved_rooms ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);
CREATE INDEX saved_rooms_owner_id_idx ON saved_rooms(owner_id, id);
