package store

import (
	"context"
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
func (s *Store) UpsertHealthDay(ctx context.Context, kind, day string, raw json.RawMessage) error {
	if !slices.Contains(healthKinds, kind) {
		return fmt.Errorf("upsert health day: unknown kind %q", kind)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO health_days (kind, day, raw) VALUES (?, ?, ?)
		ON CONFLICT (kind, day) DO UPDATE SET raw = excluded.raw`,
		kind, day, string(raw))
	if err != nil {
		return fmt.Errorf("upsert %s health day %s: %w", kind, day, err)
	}
	return nil
}

// HealthDayCounts returns how many days are stored per kind.
func (s *Store) HealthDayCounts(ctx context.Context) (map[string]int, error) {
	counts, err := countBy(ctx, s.db, `SELECT kind, COUNT(*) FROM health_days GROUP BY kind`)
	if err != nil {
		return nil, fmt.Errorf("count health days: %w", err)
	}
	return counts, nil
}
