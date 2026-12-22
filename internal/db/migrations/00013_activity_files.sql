-- Each run's FIT file, zipped as Garmin sends it, downloaded once and kept
-- for computing again (docs/designs/2026-12-22-stored-fit-files-design.md).
-- No REFERENCES to activities: the file stays when its run is deleted.
-- Postgres has no BLOB: a port changes file to BYTEA (docs/future-issues.md).

-- +goose Up
CREATE TABLE activity_files (
    activity_id   BIGINT PRIMARY KEY,
    file          BLOB NOT NULL,
    downloaded_at TEXT NOT NULL
);
