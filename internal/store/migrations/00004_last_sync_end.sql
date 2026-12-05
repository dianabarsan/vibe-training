-- When the last complete sync ended, shown on the Data page. last_sync_at
-- stays its start, the basis of the next sync window.

-- +goose Up
ALTER TABLE sync_progress ADD COLUMN last_sync_end TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sync_progress DROP COLUMN last_sync_end;
