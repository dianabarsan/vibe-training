-- The sync is rebuilt as internal/syncer
-- (docs/designs/2026-12-18-syncer-package-design.md). syncs becomes sync_log
-- with a catchup flag; sync_log_detail holds each data type's result per
-- sync; fetch_history holds each history fetch request's checkpoints, kept
-- for good (one row per request and data type). The marks,
-- per-item failures and refused types of the old sync go. Plain SQL that
-- SQLite and Postgres both run.

-- +goose Up
ALTER TABLE syncs RENAME TO sync_log;
ALTER TABLE sync_log ADD COLUMN catchup BOOLEAN NOT NULL DEFAULT FALSE;
DROP INDEX syncs_started_at;
CREATE INDEX sync_log_started_at ON sync_log (started_at);

CREATE TABLE sync_log_detail (
    sync_id   BIGINT NOT NULL REFERENCES sync_log (id),
    item_type TEXT NOT NULL,
    success   BOOLEAN NOT NULL DEFAULT FALSE,
    retry     BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (sync_id, item_type)
);

CREATE TABLE fetch_history (
    fetch_history_id BIGINT NOT NULL, -- the request time, ms since 1970
    item_type        TEXT NOT NULL,
    from_day         TEXT NOT NULL,
    to_day           TEXT NOT NULL,
    checkpoint       TEXT NOT NULL,
    ended_at         TEXT,            -- NULL while the request is unfinished
    PRIMARY KEY (fetch_history_id, item_type)
);

DROP TABLE sync_progress;
DROP TABLE sync_failures;
DROP TABLE refused_health_types;
