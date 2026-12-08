-- +goose Up
-- Elevation gain per split, in metres. Splits stored before this stay NULL:
-- they are not fetched again.
ALTER TABLE splits ADD COLUMN elev_gain_m REAL;

-- +goose Down
ALTER TABLE splits DROP COLUMN elev_gain_m;
