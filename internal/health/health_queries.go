package health

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// UpsertDay stores Garmin's raw JSON for healthType on one
// day, replacing what was stored for that day.
func UpsertDay(ctx context.Context, database *db.DB, healthType, day string, raw json.RawMessage) error {
	if !slices.Contains(Types, healthType) {
		return fmt.Errorf("upsert health day: unknown type %q", healthType)
	}
	_, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO health_days (type, day, raw) VALUES (?, ?, ?)
		ON CONFLICT (type, day) DO UPDATE SET raw = excluded.raw`,
		healthType,
		day,
		string(raw),
	)
	if err != nil {
		return fmt.Errorf("upsert %s health day %s: %w", healthType, day, err)
	}
	return nil
}

// GetCountsByType returns how many days are stored per type.
func GetCountsByType(ctx context.Context, database *db.DB) (map[string]int, error) {
	counts, err := db.CountBy(ctx, database.SQL(), `SELECT type, COUNT(*) FROM health_days GROUP BY type`)
	if err != nil {
		return nil, fmt.Errorf("count health days: %w", err)
	}
	return counts, nil
}

// GetDays returns the stored days of healthType from fromDay to toDay
// (inclusive), oldest first.
func GetDays(ctx context.Context, database *db.DB, healthType, fromDay, toDay string) ([]Day, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT day, raw FROM health_days WHERE type = ? AND day BETWEEN ? AND ? ORDER BY day`,
		healthType,
		fromDay,
		toDay,
	)
	days, err := db.ScanAll(rows, err, func(rows *sql.Rows) (day Day, err error) {
		var raw string
		err = rows.Scan(&day.Day, &raw)
		day.Raw = json.RawMessage(raw)
		return day, err
	})
	if err != nil {
		return nil, fmt.Errorf("health days %s %s to %s: %w", healthType, fromDay, toDay, err)
	}
	return days, nil
}

// HasDay reports whether healthType is stored for day (YYYY-MM-DD).
func HasDay(ctx context.Context, database *db.DB, healthType, day string) (bool, error) {
	var stored bool
	err := database.SQL().QueryRowContext(
		ctx,
		`SELECT EXISTS (SELECT 1 FROM health_days WHERE type = ? AND day = ?)`,
		healthType,
		day,
	).Scan(&stored)
	if err != nil {
		return false, fmt.Errorf("is %s stored for %s: %w", healthType, day, err)
	}
	return stored, nil
}
