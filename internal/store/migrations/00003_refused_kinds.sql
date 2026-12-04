-- Health kinds Garmin refused (HTTP 403), with the first day whose data is
-- still to fetch once Garmin provides the kind again.

-- +goose Up
CREATE TABLE refused_kinds (
    kind     TEXT PRIMARY KEY,
    from_day TEXT NOT NULL
);

-- +goose Down
DROP TABLE refused_kinds;
