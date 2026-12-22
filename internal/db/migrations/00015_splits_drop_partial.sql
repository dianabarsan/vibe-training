-- Splits are no longer marked partial: a lap over 1 km is cut into its
-- kilometres, and the model sees each split's distance (owner, 2026-12-22).

-- +goose Up
ALTER TABLE splits DROP COLUMN partial;

-- +goose Down
ALTER TABLE splits ADD COLUMN partial BOOLEAN NOT NULL DEFAULT FALSE;
