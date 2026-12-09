package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
)

// Kinds of daily health data, one stored day per kind.
const (
	KindDaily  = "daily"
	KindSleep  = "sleep"
	KindHRV    = "hrv"
	KindVO2Max = "vo2max"
)

var healthKinds = []string{KindDaily, KindSleep, KindHRV, KindVO2Max}

// UpsertHealthDay stores Garmin's raw JSON for one kind of health data on one
// day, replacing what was stored for that day.
func (store *Store) UpsertHealthDay(ctx context.Context, kind, day string, raw json.RawMessage) error {
	if !slices.Contains(healthKinds, kind) {
		return fmt.Errorf("upsert health day: unknown kind %q", kind)
	}
	_, err := store.db.ExecContext(
		ctx,
		`
		INSERT INTO health_days (kind, day, raw) VALUES (?, ?, ?)
		ON CONFLICT (kind, day) DO UPDATE SET raw = excluded.raw`,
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
func (store *Store) HealthDayCounts(ctx context.Context) (map[string]int, error) {
	counts, err := countBy(ctx, store.db, `SELECT kind, COUNT(*) FROM health_days GROUP BY kind`)
	if err != nil {
		return nil, fmt.Errorf("count health days: %w", err)
	}
	return counts, nil
}

// RefusedKinds returns, per health kind Garmin refused, the first day whose
// data is still to fetch once Garmin provides it.
func (store *Store) RefusedKinds(ctx context.Context) (map[string]string, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT kind, from_day FROM refused_kinds`)
	pairs, err := scanAll(rows, err, func(rows *sql.Rows) (pair [2]string, err error) {
		return pair, rows.Scan(&pair[0], &pair[1])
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
func (store *Store) SetRefusedFrom(ctx context.Context, kind, fromDay string) error {
	if _, err := store.db.ExecContext(
		ctx,
		`
		INSERT INTO refused_kinds (kind, from_day) VALUES (?, ?)
		ON CONFLICT (kind) DO UPDATE SET from_day = excluded.from_day`,
		kind,
		fromDay,
	); err != nil {
		return fmt.Errorf("set refused %s: %w", kind, err)
	}
	return nil
}

// RefuseFrom records that kind's history from fromDay is still to fetch,
// keeping the saved day if it is earlier.
func (store *Store) RefuseFrom(ctx context.Context, kind, fromDay string) error {
	if _, err := store.db.ExecContext(
		ctx,
		`
		INSERT INTO refused_kinds (kind, from_day) VALUES (?, ?)
		ON CONFLICT (kind) DO UPDATE SET from_day = excluded.from_day
		WHERE excluded.from_day < refused_kinds.from_day`,
		kind,
		fromDay,
	); err != nil {
		return fmt.Errorf("refuse %s from %s: %w", kind, fromDay, err)
	}
	return nil
}

// ClearRefused forgets kind's missing history, once it is fetched.
func (store *Store) ClearRefused(ctx context.Context, kind string) error {
	if _, err := store.db.ExecContext(ctx, `DELETE FROM refused_kinds WHERE kind = ?`, kind); err != nil {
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
func (store *Store) HealthDays(ctx context.Context, kind, fromDay, toDay string) ([]HealthDay, error) {
	rows, err := store.db.QueryContext(
		ctx,
		`
		SELECT day, raw FROM health_days WHERE kind = ? AND day BETWEEN ? AND ? ORDER BY day`,
		kind,
		fromDay,
		toDay,
	)
	days, err := scanAll(rows, err, func(rows *sql.Rows) (day HealthDay, err error) {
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
