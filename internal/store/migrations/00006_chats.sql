-- Chats and their messages, and the activity type ids. Plain SQL that SQLite
-- and Postgres both accept, except the INTEGER PRIMARY KEY ids noted in 00001
-- (Postgres needs GENERATED ALWAYS AS IDENTITY). Times are TEXT in fixed-width
-- RFC 3339. 00007 fills the new activity columns from the raw JSON.

-- +goose Up
CREATE TABLE chats (
    id              INTEGER PRIMARY KEY,
    title           TEXT NOT NULL,
    started_at      TEXT NOT NULL,
    last_message_at TEXT NOT NULL
);
CREATE INDEX chats_last_message_at ON chats (last_message_at);

CREATE TABLE messages (
    id           INTEGER PRIMARY KEY,
    chat_id      BIGINT NOT NULL REFERENCES chats (id) ON DELETE CASCADE,
    seq          INTEGER NOT NULL,
    turn         INTEGER NOT NULL,
    round        INTEGER NOT NULL DEFAULT 0,
    role         TEXT NOT NULL,
    content      TEXT NOT NULL DEFAULT '',
    tool_calls   TEXT NOT NULL DEFAULT '',
    tool_call_id TEXT NOT NULL DEFAULT '',
    tool_name    TEXT NOT NULL DEFAULT '',
    tool_args    TEXT NOT NULL DEFAULT '',
    model        TEXT NOT NULL DEFAULT '',
    tokens_in    INTEGER NOT NULL DEFAULT 0,
    tokens_out   INTEGER NOT NULL DEFAULT 0,
    duration_ms  BIGINT NOT NULL DEFAULT 0,
    is_error     BOOLEAN NOT NULL DEFAULT FALSE,
    error_id     BIGINT REFERENCES errors (id),
    sync_id      BIGINT REFERENCES syncs (id),
    data_fresh   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TEXT NOT NULL,
    UNIQUE (chat_id, seq)
);
CREATE INDEX messages_chat_seq ON messages (chat_id, seq);

ALTER TABLE activities ADD COLUMN type_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE activities ADD COLUMN parent_type_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE activities ADD COLUMN parent_type_key TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE activities DROP COLUMN parent_type_key;
ALTER TABLE activities DROP COLUMN parent_type_id;
ALTER TABLE activities DROP COLUMN type_id;
DROP TABLE messages;
DROP TABLE chats;
