DROP INDEX saved_rooms_owner_id_idx;
ALTER TABLE saved_rooms DROP COLUMN revision;
ALTER TABLE preferences DROP COLUMN revision;
