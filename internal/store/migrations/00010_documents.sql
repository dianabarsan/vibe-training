-- The searchable pieces of past talk: one per user message, per final reply
-- and per archived chat memory entry, with the embedding the search compares.
-- Times are fixed-width RFC 3339 UTC text, except date, which is local
-- "YYYY-MM-DD HH:MM:SS" (NULL for an undated memory entry). link_id is the
-- message id or the memory_archive id, by kind. Plain SQL that SQLite and
-- Postgres both run. INTEGER PRIMARY KEY is SQLite's auto-increment id; a
-- Postgres port changes it to an identity column and BLOB to BYTEA.

-- +goose Up
CREATE TABLE documents (
    id                INTEGER PRIMARY KEY,
    kind              TEXT NOT NULL,
    date              TEXT,
    approx            BOOLEAN NOT NULL DEFAULT FALSE,
    text              TEXT NOT NULL,
    link_id           BIGINT NOT NULL,
    embedding         BLOB,
    embedding_model   TEXT NOT NULL DEFAULT '',
    embedded_at       TEXT NOT NULL DEFAULT '',
    embed_tokens      INTEGER NOT NULL DEFAULT 0,
    embed_duration_ms INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX documents_kind_date ON documents (kind, date);

-- +goose Down
DROP TABLE documents;
