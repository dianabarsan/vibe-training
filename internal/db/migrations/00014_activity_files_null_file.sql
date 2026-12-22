-- A run whose download Garmin rejects gets a row with file NULL, so it isn't
-- downloaded again; the error is in the errors table (owner, 2026-12-22).
-- SQLite can't drop NOT NULL in place, so the table is rebuilt.

-- +goose Up
CREATE TABLE activity_files_new (
    activity_id   BIGINT PRIMARY KEY,
    file          BLOB,
    downloaded_at TEXT NOT NULL
);
INSERT INTO activity_files_new (activity_id, file, downloaded_at)
    SELECT activity_id, file, downloaded_at FROM activity_files;
DROP TABLE activity_files;
ALTER TABLE activity_files_new RENAME TO activity_files;
