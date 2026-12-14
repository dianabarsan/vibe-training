-- Memory: about-me versions, the entries split from them or written in chat,
-- and the archive of replaced or deleted chat entries. Times are fixed-width
-- RFC 3339 UTC text, except memory dates, which are local "YYYY-MM-DD HH:MM:SS".
-- Plain SQL that SQLite and Postgres both run. INTEGER PRIMARY KEY is
-- SQLite's auto-increment id; a Postgres port changes it to an identity column.

-- +goose Up
CREATE TABLE about_me (
    id             INTEGER PRIMARY KEY,
    text           TEXT NOT NULL,
    created_at     TEXT NOT NULL,
    split_status   TEXT NOT NULL,
    split_error_id BIGINT REFERENCES errors (id)
);

CREATE TABLE memories (
    id          INTEGER PRIMARY KEY,
    key         TEXT NOT NULL,
    kind        TEXT NOT NULL,
    source      TEXT NOT NULL,
    text        TEXT NOT NULL,
    reason      TEXT NOT NULL DEFAULT '',
    about_me_id BIGINT REFERENCES about_me (id),
    message_id  BIGINT REFERENCES messages (id),
    date        TEXT,
    approx      BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (key, source)
);

CREATE TABLE memory_archive (
    id                     INTEGER PRIMARY KEY,
    key                    TEXT NOT NULL,
    kind                   TEXT NOT NULL,
    source                 TEXT NOT NULL,
    text                   TEXT NOT NULL,
    reason                 TEXT NOT NULL DEFAULT '',
    about_me_id            BIGINT REFERENCES about_me (id),
    message_id             BIGINT REFERENCES messages (id),
    date                   TEXT,
    approx                 BOOLEAN NOT NULL DEFAULT FALSE,
    archived_at            TEXT NOT NULL,
    archived_by            TEXT NOT NULL,
    archive_reason         TEXT NOT NULL DEFAULT '',
    replaced_by_message_id BIGINT REFERENCES messages (id)
);

-- +goose Down
DROP TABLE memory_archive;
DROP TABLE memories;
DROP TABLE about_me;
