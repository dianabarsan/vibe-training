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
	Day     string
	TypeKey string
	// TypeID is Garmin's id for TypeKey; ParentTypeID is its parent type's id.
	// ParentTypeKey is the key of the stored activity whose TypeID is
	// ParentTypeID, empty when none is stored (strength_training's parent 29).
	// The store fills it when writing; a value passed to UpsertActivity is ignored.
	TypeID        int64
	ParentTypeID  int64
	ParentTypeKey string
	Name          string
	DistanceM     float64
	DurationS     float64
	AvgHR         float64
	Raw           json.RawMessage
}

// UpsertActivity inserts or updates a. changed is true when a is new or its
// distance, duration or type differ from the stored row. A changed activity
// loses its splits, its no-splits mark and any splits failure, so a run shows
// up again in RunsNeedingSplits and a former run keeps no splits.
func (store *Store) UpsertActivity(ctx context.Context, activity Activity) (changed bool, err error) {
	err = store.inTx(ctx, func(tx *sql.Tx) error {
		changed, err = activityChanged(ctx, tx, activity)
		if err != nil {
			return err
		}
		if changed {
			if err := resetSplits(ctx, tx, activity.ID); err != nil {
				return err
			}
		}
		return writeActivity(ctx, tx, activity)
	})
	if err != nil {
		return false, fmt.Errorf("upsert activity %d: %w", activity.ID, err)
	}
	return changed, nil
}

func activityChanged(ctx context.Context, tx *sql.Tx, activity Activity) (bool, error) {
	var dist, dur float64
	var typeKey string
	err := tx.QueryRowContext(
		ctx,
		`SELECT distance_m, duration_s, type_key FROM activities WHERE id = ?`,
		activity.ID,
	).Scan(&dist, &dur, &typeKey)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return dist != activity.DistanceM || dur != activity.DurationS || typeKey != activity.TypeKey, nil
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

func writeActivity(ctx context.Context, tx *sql.Tx, activity Activity) error {
	_, err := tx.ExecContext(
		ctx,
		`
		INSERT INTO activities (id, start_local, day, type_key, type_id, parent_type_id, parent_type_key,
			name, distance_m, duration_s, avg_hr, raw)
		VALUES (?, ?, ?, ?, ?, ?,
			COALESCE((SELECT type_key FROM activities WHERE type_id = ? AND type_id <> 0 LIMIT 1), ''),
			?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			start_local = excluded.start_local,
			day = excluded.day,
			type_key = excluded.type_key,
			type_id = excluded.type_id,
			parent_type_id = excluded.parent_type_id,
			parent_type_key = excluded.parent_type_key,
			name = excluded.name,
			distance_m = excluded.distance_m,
			duration_s = excluded.duration_s,
			avg_hr = excluded.avg_hr,
			raw = excluded.raw`,
		activity.ID,
		activity.StartLocal.Format(localLayout),
		activity.Day,
		activity.TypeKey,
		activity.TypeID,
		activity.ParentTypeID,
		activity.ParentTypeID,
		activity.Name,
		activity.DistanceM,
		activity.DurationS,
		activity.AvgHR,
		string(activity.Raw),
	)
	if err != nil {
		return err
	}
	return fillParentTypeKey(ctx, tx, activity.TypeID, activity.TypeKey)
}

// FillParentTypeKey sets parent_type_key to key on the activities whose parent
// type is typeID and that have none yet.
func (store *Store) FillParentTypeKey(ctx context.Context, typeID int64, key string) error {
	err := store.inTx(ctx, func(tx *sql.Tx) error { return fillParentTypeKey(ctx, tx, typeID, key) })
	if err != nil {
		return fmt.Errorf("fill parent type key of %d: %w", typeID, err)
	}
	return nil
}

func fillParentTypeKey(ctx context.Context, tx *sql.Tx, typeID int64, key string) error {
	if typeID == 0 || key == "" {
		return nil
	}
	_, err := tx.ExecContext(
		ctx,
		`UPDATE activities SET parent_type_key = ? WHERE parent_type_id = ? AND parent_type_key = ''`,
		key,
		typeID,
	)
	return err
}

// DeleteActivitiesNotIn deletes the activities from fromDay to toDay
// (inclusive) whose IDs are not in keep, with their splits and any splits
// failure.
func (store *Store) DeleteActivitiesNotIn(ctx context.Context, fromDay, toDay string, keep []int64) (deleted int, err error) {
	err = store.inTx(ctx, func(tx *sql.Tx) error {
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
func (store *Store) LatestActivities(ctx context.Context, limit int) ([]Activity, error) {
	if err := checkLimit(limit); err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	acts, err := store.latestActivities(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	return acts, nil
}

func (store *Store) latestActivities(ctx context.Context, limit int) ([]Activity, error) {
	rows, err := store.db.QueryContext(
		ctx,
		`
		SELECT `+activityColumns+`
		FROM activities ORDER BY day DESC, start_local DESC, id DESC LIMIT ?`,
		limit,
	)
	return scanAll(rows, err, scanActivity)
}

// activityColumns lists, in scanActivity's order, every column but raw.
const activityColumns = `id, start_local, day, type_key, type_id, parent_type_id, parent_type_key,
	name, distance_m, duration_s, avg_hr`

func scanActivity(rows *sql.Rows) (Activity, error) {
	return readActivity(rows)
}

// readActivity scans activityColumns, then extra destinations for any columns
// selected after them.
func readActivity(row interface{ Scan(...any) error }, extra ...any) (Activity, error) {
	var activity Activity
	var start string
	dest := append(
		[]any{
			&activity.ID,
			&start,
			&activity.Day,
			&activity.TypeKey,
			&activity.TypeID,
			&activity.ParentTypeID,
			&activity.ParentTypeKey,
			&activity.Name,
			&activity.DistanceM,
			&activity.DurationS,
			&activity.AvgHR,
		},
		extra...,
	)
	if err := row.Scan(dest...); err != nil {
		return Activity{}, err
	}
	var err error
	if activity.StartLocal, err = time.Parse(localLayout, start); err != nil {
		return Activity{}, fmt.Errorf("activity %d start: %w", activity.ID, err)
	}
	return activity, nil
}

// ActivityCounts returns how many activities are stored per type key.
func (store *Store) ActivityCounts(ctx context.Context) (map[string]int, error) {
	counts, err := countBy(ctx, store.db, `SELECT type_key, COUNT(*) FROM activities GROUP BY type_key`)
	if err != nil {
		return nil, fmt.Errorf("count activities: %w", err)
	}
	return counts, nil
}
