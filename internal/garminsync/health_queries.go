package garminsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// Kinds of daily health data, one stored day per kind.
const (
	KindDaily  = "daily"
	KindSleep  = "sleep"
	KindHRV    = "hrv"
	KindVO2Max = "vo2max"
)

// UpsertHealthDay stores Garmin's raw JSON for one kind of health data on one
// day, replacing what was stored for that day.
func UpsertHealthDay(ctx context.Context, database *db.DB, kind, day string, raw json.RawMessage) error {
	if !slices.Contains(healthKinds, kind) {
		return fmt.Errorf("upsert health day: unknown kind %q", kind)
	}
	_, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO health_days (type, day, raw) VALUES (?, ?, ?)
		ON CONFLICT (type, day) DO UPDATE SET raw = excluded.raw`,
		kind,
		day,
		string(raw),
	)
	if err != nil {
		return fmt.Errorf("upsert %s health day %s: %w", kind, day, err)
	}
	return nil
}

// HealthDayCounts returns how many days are stored per kind.
func HealthDayCounts(ctx context.Context, database *db.DB) (map[string]int, error) {
	counts, err := db.CountBy(ctx, database.SQL(), `SELECT type, COUNT(*) FROM health_days GROUP BY type`)
	if err != nil {
		return nil, fmt.Errorf("count health days: %w", err)
	}
	return counts, nil
}

// RefusedKinds returns, per health kind Garmin refused, the first day whose
// data is still to fetch once Garmin provides it.
func RefusedKinds(ctx context.Context, database *db.DB) (map[string]string, error) {
	rows, err := database.SQL().QueryContext(ctx, `SELECT type, from_day FROM refused_health_types`)
	pairs, err := db.ScanAll(rows, err, func(rows *sql.Rows) (pair [2]string, err error) {
		err = rows.Scan(&pair[0], &pair[1])
		return pair, err
	})
	if err != nil {
		return nil, fmt.Errorf("refused kinds: %w", err)
	}
	out := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		out[pair[0]] = pair[1]
	}
	return out, nil
}

// SetRefusedFrom saves fromDay as the first day of kind still to fetch,
// replacing any earlier value.
func SetRefusedFrom(ctx context.Context, database *db.DB, kind, fromDay string) error {
	if _, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO refused_health_types (type, from_day) VALUES (?, ?)
		ON CONFLICT (type) DO UPDATE SET from_day = excluded.from_day`,
		kind,
		fromDay,
	); err != nil {
		return fmt.Errorf("set refused %s: %w", kind, err)
	}
	return nil
}

// RefuseFrom records that kind's history from fromDay is still to fetch,
// keeping the saved day if it is earlier.
func RefuseFrom(ctx context.Context, database *db.DB, kind, fromDay string) error {
	if _, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO refused_health_types (type, from_day) VALUES (?, ?)
		ON CONFLICT (type) DO UPDATE SET from_day = excluded.from_day
		WHERE excluded.from_day < refused_health_types.from_day`,
		kind,
		fromDay,
	); err != nil {
		return fmt.Errorf("refuse %s from %s: %w", kind, fromDay, err)
	}
	return nil
}

// ClearRefused forgets kind's missing history, once it is fetched.
func ClearRefused(ctx context.Context, database *db.DB, kind string) error {
	if _, err := database.SQL().ExecContext(ctx, `DELETE FROM refused_health_types WHERE type = ?`, kind); err != nil {
		return fmt.Errorf("clear refused %s: %w", kind, err)
	}
	return nil
}

// HealthDay is one stored day of one kind of health data.
type HealthDay struct {
	Day string
	Raw json.RawMessage
}

// HealthDays returns the stored days of kind from fromDay to toDay
// (inclusive), oldest first.
func HealthDays(ctx context.Context, database *db.DB, kind, fromDay, toDay string) ([]HealthDay, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT day, raw FROM health_days WHERE type = ? AND day BETWEEN ? AND ? ORDER BY day`,
		kind,
		fromDay,
		toDay,
	)
	days, err := db.ScanAll(rows, err, func(rows *sql.Rows) (day HealthDay, err error) {
		var raw string
		err = rows.Scan(&day.Day, &raw)
		day.Raw = json.RawMessage(raw)
		return day, err
	})
	if err != nil {
		return nil, fmt.Errorf("health days %s %s to %s: %w", kind, fromDay, toDay, err)
	}
	return days, nil
}
