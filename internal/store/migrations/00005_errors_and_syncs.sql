-- Every error in one table, and one row per sync run. sync_log moves into
-- errors: every row it held was an error. Plain SQL that SQLite and Postgres
-- both accept, except the INTEGER PRIMARY KEY ids noted in 00001 (Postgres
-- needs GENERATED ALWAYS AS IDENTITY). Times are TEXT in fixed-width RFC 3339.

-- +goose Up
CREATE TABLE errors (
    id        INTEGER PRIMARY KEY,
    at        TEXT NOT NULL,
    type      TEXT NOT NULL,
    link_id   BIGINT,
    tool_name TEXT NOT NULL DEFAULT '',
    code      TEXT NOT NULL DEFAULT '',
    message   TEXT NOT NULL DEFAULT '',
    detail    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX errors_type_at ON errors (type, at);

CREATE TABLE syncs (
    id          INTEGER PRIMARY KEY,
    started_at  TEXT NOT NULL,
    ended_at    TEXT,
    duration_ms BIGINT,
    trigger     TEXT NOT NULL,
    from_day    TEXT NOT NULL DEFAULT '',
    to_day      TEXT NOT NULL DEFAULT '',
    activities  INTEGER NOT NULL DEFAULT 0,
    health_days INTEGER NOT NULL DEFAULT 0,
    splits      INTEGER NOT NULL DEFAULT 0,
    outcome     TEXT NOT NULL DEFAULT '',
    error_id    BIGINT REFERENCES errors (id)
);
CREATE INDEX syncs_started_at ON syncs (started_at);

INSERT INTO errors (at, type, code, message, detail)
SELECT at, 'sync', kind, reason,
    '{"phase":"' || REPLACE(REPLACE(phase, '\', '\\'), '"', '\"') ||
    '","item":"' || REPLACE(REPLACE(item, '\', '\\'), '"', '\"') ||
    '","attempt":' || CAST(attempt AS TEXT) ||
    ',"requests_so_far":' || CAST(requests_so_far AS TEXT) || '}'
FROM sync_log ORDER BY at, id;

DROP TABLE sync_log;

-- +goose Down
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
DROP TABLE syncs;
DROP TABLE errors;
