-- The word "kind" becomes "type" everywhere (owner decision, 2026-12-17):
-- the kind columns are renamed type, refused_kinds becomes
-- refused_health_types (it only ever holds health types), and the documents
-- index follows its column. Plain SQL that SQLite and Postgres both run.

-- +goose Up
ALTER TABLE health_days RENAME COLUMN kind TO type;
ALTER TABLE refused_kinds RENAME COLUMN kind TO type;
ALTER TABLE refused_kinds RENAME TO refused_health_types;
ALTER TABLE memories RENAME COLUMN kind TO type;
ALTER TABLE memory_archive RENAME COLUMN kind TO type;
ALTER TABLE documents RENAME COLUMN kind TO type;
DROP INDEX documents_kind_date;
CREATE INDEX documents_type_date ON documents (type, date);

-- +goose Down
DROP INDEX documents_type_date;
ALTER TABLE documents RENAME COLUMN type TO kind;
CREATE INDEX documents_kind_date ON documents (kind, date);
ALTER TABLE memory_archive RENAME COLUMN type TO kind;
ALTER TABLE memories RENAME COLUMN type TO kind;
ALTER TABLE refused_health_types RENAME TO refused_kinds;
ALTER TABLE refused_kinds RENAME COLUMN type TO kind;
ALTER TABLE health_days RENAME COLUMN type TO kind;
