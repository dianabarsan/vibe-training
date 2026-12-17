package garminsync

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// GetRefusedHealthTypes returns, per health type Garmin refused, the first day whose
// data is still to fetch once Garmin provides it.
func GetRefusedHealthTypes(ctx context.Context, database *db.DB) (map[string]string, error) {
	rows, err := database.SQL().QueryContext(ctx, `SELECT type, from_day FROM refused_health_types`)
	pairs, err := db.ScanAll(rows, err, func(rows *sql.Rows) (pair [2]string, err error) {
		err = rows.Scan(&pair[0], &pair[1])
		return pair, err
	})
	if err != nil {
		return nil, fmt.Errorf("refused types: %w", err)
	}
	out := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		out[pair[0]] = pair[1]
	}
	return out, nil
}

// SetRefusedFrom saves fromDay as the first day of healthType still to fetch,
// replacing any earlier value.
func SetRefusedFrom(ctx context.Context, database *db.DB, healthType, fromDay string) error {
	if _, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO refused_health_types (type, from_day) VALUES (?, ?)
		ON CONFLICT (type) DO UPDATE SET from_day = excluded.from_day`,
		healthType,
		fromDay,
	); err != nil {
		return fmt.Errorf("set refused %s: %w", healthType, err)
	}
	return nil
}

// RefuseFrom records that healthType's history from fromDay is still to fetch,
// keeping the saved day if it is earlier.
func RefuseFrom(ctx context.Context, database *db.DB, healthType, fromDay string) error {
	if _, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO refused_health_types (type, from_day) VALUES (?, ?)
		ON CONFLICT (type) DO UPDATE SET from_day = excluded.from_day
		WHERE excluded.from_day < refused_health_types.from_day`,
		healthType,
		fromDay,
	); err != nil {
		return fmt.Errorf("refuse %s from %s: %w", healthType, fromDay, err)
	}
	return nil
}

// DeleteRefused forgets healthType's missing history, once it is fetched.
func DeleteRefused(ctx context.Context, database *db.DB, healthType string) error {
	if _, err := database.SQL().ExecContext(ctx, `DELETE FROM refused_health_types WHERE type = ?`, healthType); err != nil {
		return fmt.Errorf("clear refused %s: %w", healthType, err)
	}
	return nil
}
