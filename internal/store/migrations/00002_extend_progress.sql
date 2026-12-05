-- Progress of "Fetch another year": per phase, the last day of the added
-- year still to fetch (extend_to) and the "done to" mark to jump back to once
-- it is fetched (resume_at). Both '' when no extension is pending.

-- +goose Up
ALTER TABLE sync_progress ADD COLUMN activities_extend_to TEXT NOT NULL DEFAULT '';
ALTER TABLE sync_progress ADD COLUMN activities_resume_at TEXT NOT NULL DEFAULT '';
ALTER TABLE sync_progress ADD COLUMN health_extend_to TEXT NOT NULL DEFAULT '';
ALTER TABLE sync_progress ADD COLUMN health_resume_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sync_progress DROP COLUMN health_resume_at;
ALTER TABLE sync_progress DROP COLUMN health_extend_to;
ALTER TABLE sync_progress DROP COLUMN activities_resume_at;
ALTER TABLE sync_progress DROP COLUMN activities_extend_to;
