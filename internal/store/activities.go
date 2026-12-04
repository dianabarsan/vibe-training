package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// runningMarker is the substring every Garmin running type key contains
// (running, trail_running, treadmill_running, track_running).
const runningMarker = "running"

// runningFilter is the SQL form of IsRun, for a column named type_key.
const runningFilter = "type_key LIKE '%" + runningMarker + "%'"

// IsRun reports whether a Garmin activity type key is a kind of run.
func IsRun(typeKey string) bool {
	return strings.Contains(typeKey, runningMarker)
}

// Activity is one Garmin activity with the fields the app reads directly.
// Raw keeps Garmin's original JSON so later stages can derive more.
type Activity struct {
	ID int64
	// StartLocal is the local wall-clock start; its offset is kept.
	StartLocal time.Time
	// Day is the local calendar day, YYYY-MM-DD.
	Day       string
	TypeKey   string
	Name      string
	DistanceM float64
	DurationS float64
	AvgHR     float64
	Raw       json.RawMessage
}

// UpsertActivity inserts or updates a. changed is true when a is new or its
// distance, duration or type differ from the stored row. A changed activity
// loses its splits, its no-splits mark and any splits failure, so a run shows
// up again in RunsNeedingSplits and a former run keeps no splits.
func (s *Store) UpsertActivity(ctx context.Context, a Activity) (changed bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		changed, err = activityChanged(ctx, tx, a)
		if err != nil {
			return err
		}
		if changed {
			if err := resetSplits(ctx, tx, a.ID); err != nil {
				return err
			}
		}
		return writeActivity(ctx, tx, a)
	})
	if err != nil {
		return false, fmt.Errorf("upsert activity %d: %w", a.ID, err)
	}
	return changed, nil
}

func activityChanged(ctx context.Context, tx *sql.Tx, a Activity) (bool, error) {
	var dist, dur float64
	var typeKey string
	err := tx.QueryRowContext(ctx,
		`SELECT distance_m, duration_s, type_key FROM activities WHERE id = ?`, a.ID,
	).Scan(&dist, &dur, &typeKey)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return dist != a.DistanceM || dur != a.DurationS || typeKey != a.TypeKey, nil
}

func resetSplits(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM splits WHERE activity_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE activities SET no_splits = FALSE WHERE id = ?`, id); err != nil {
		return err
	}
	return clearSplitsFailure(ctx, tx, id)
}

// clearSplitsFailure forgets the failed attempts at the activity's splits.
func clearSplitsFailure(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sync_failures WHERE item = ?`, SplitsItem(id))
	return err
}

func writeActivity(ctx context.Context, tx *sql.Tx, a Activity) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO activities (id, start_local, day, type_key, name, distance_m, duration_s, avg_hr, raw)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			start_local = excluded.start_local,
			day = excluded.day,
			type_key = excluded.type_key,
			name = excluded.name,
			distance_m = excluded.distance_m,
			duration_s = excluded.duration_s,
			avg_hr = excluded.avg_hr,
			raw = excluded.raw`,
		a.ID, a.StartLocal.Format(localLayout), a.Day, a.TypeKey, a.Name,
		a.DistanceM, a.DurationS, a.AvgHR, string(a.Raw))
	return err
}

// DeleteActivitiesNotIn deletes the activities from fromDay to toDay
// (inclusive) whose IDs are not in keep, with their splits and any splits
// failure.
func (s *Store) DeleteActivitiesNotIn(ctx context.Context, fromDay, toDay string, keep []int64) (deleted int, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		ids, err := activityIDsBetween(ctx, tx, fromDay, toDay)
		if err != nil {
			return err
		}
		kept := make(map[int64]bool, len(keep))
		for _, id := range keep {
			kept[id] = true
		}
		for _, id := range ids {
			if kept[id] {
				continue
			}
			// Splits go with the activity through ON DELETE CASCADE.
			if _, err := tx.ExecContext(ctx, `DELETE FROM activities WHERE id = ?`, id); err != nil {
				return err
			}
			if err := clearSplitsFailure(ctx, tx, id); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("delete activities %s to %s: %w", fromDay, toDay, err)
	}
	return deleted, nil
}

func activityIDsBetween(ctx context.Context, tx *sql.Tx, fromDay, toDay string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM activities WHERE day BETWEEN ? AND ?`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// LatestActivities returns up to limit activities, newest first, without Raw.
// limit must be positive.
func (s *Store) LatestActivities(ctx context.Context, limit int) ([]Activity, error) {
	if err := checkLimit(limit); err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	acts, err := s.latestActivities(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	return acts, nil
}

func (s *Store) latestActivities(ctx context.Context, limit int) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, start_local, day, type_key, name, distance_m, duration_s, avg_hr
		FROM activities ORDER BY day DESC, start_local DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	var acts []Activity
	for rows.Next() {
		var a Activity
		var start string
		if err := rows.Scan(&a.ID, &start, &a.Day, &a.TypeKey, &a.Name, &a.DistanceM, &a.DurationS, &a.AvgHR); err != nil {
			return nil, err
		}
		if a.StartLocal, err = time.Parse(localLayout, start); err != nil {
			return nil, fmt.Errorf("activity %d start: %w", a.ID, err)
		}
		acts = append(acts, a)
	}
	return acts, rows.Err()
}

// ActivityCounts returns how many activities are stored per type key.
func (s *Store) ActivityCounts(ctx context.Context) (map[string]int, error) {
	counts, err := countBy(ctx, s.db, `SELECT type_key, COUNT(*) FROM activities GROUP BY type_key`)
	if err != nil {
		return nil, fmt.Errorf("count activities: %w", err)
	}
	return counts, nil
}

// EarliestDay returns the day of the oldest stored activity, or "" if none.
func (s *Store) EarliestDay(ctx context.Context) (string, error) {
	var day sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(day) FROM activities`).Scan(&day); err != nil {
		return "", fmt.Errorf("earliest activity day: %w", err)
	}
	return day.String, nil
}
