-- Garmin data for stage 2. Plain SQL that SQLite and Postgres both accept,
-- except the sync_log id noted below. Times are TEXT in fixed-width RFC 3339
-- so they sort as text; days are TEXT YYYY-MM-DD.

-- +goose Up
CREATE TABLE activities (
    id          BIGINT PRIMARY KEY,
    start_local TEXT NOT NULL,
    day         TEXT NOT NULL,
    type_key    TEXT NOT NULL,
    name        TEXT NOT NULL,
    distance_m  DOUBLE PRECISION NOT NULL,
    duration_s  DOUBLE PRECISION NOT NULL,
    avg_hr      DOUBLE PRECISION NOT NULL,
    no_splits   BOOLEAN NOT NULL DEFAULT FALSE,
    raw         TEXT NOT NULL
);
CREATE INDEX activities_day ON activities (day);

CREATE TABLE splits (
    activity_id BIGINT NOT NULL REFERENCES activities (id) ON DELETE CASCADE,
    idx         INTEGER NOT NULL,
    distance_m  DOUBLE PRECISION NOT NULL,
    duration_s  DOUBLE PRECISION NOT NULL,
    avg_hr      DOUBLE PRECISION NOT NULL,
    partial     BOOLEAN NOT NULL,
    PRIMARY KEY (activity_id, idx)
);

CREATE TABLE health_days (
    kind TEXT NOT NULL,
    day  TEXT NOT NULL,
    raw  TEXT NOT NULL,
    PRIMARY KEY (kind, day)
);

-- One row only (id = 1).
CREATE TABLE sync_progress (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    backfill_from      TEXT NOT NULL,
    activities_done_to TEXT NOT NULL,
    health_done_to     TEXT NOT NULL,
    last_sync_at       TEXT NOT NULL
);

CREATE TABLE sync_failures (
    item     TEXT PRIMARY KEY,
    attempts INTEGER NOT NULL,
    reason   TEXT NOT NULL
);

-- INTEGER PRIMARY KEY numbers rows automatically in SQLite; Postgres needs
-- GENERATED ALWAYS AS IDENTITY here instead.
CREATE TABLE sync_log (
    id              INTEGER PRIMARY KEY,
    at              TEXT NOT NULL,
    kind            TEXT NOT NULL,
    phase           TEXT NOT NULL,
    item            TEXT NOT NULL,
    attempt         INTEGER NOT NULL,
    requests_so_far INTEGER NOT NULL,
    reason          TEXT NOT NULL
);

-- +goose Down
DROP TABLE sync_log;
DROP TABLE sync_failures;
DROP TABLE sync_progress;
DROP TABLE health_days;
DROP TABLE splits;
DROP TABLE activities;
