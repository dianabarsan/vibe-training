package activities

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// localLayout keeps the wall clock and its offset of an activity's local
// start time.
const localLayout = "2006-01-02T15:04:05Z07:00"

// runningFilter is the SQL form of IsRun, for a column named type_key.
const runningFilter = "type_key LIKE '%" + runningMarker + "%'"

func hasActivityChanged(ctx context.Context, tx *sql.Tx, activity Activity) (bool, error) {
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
	return nil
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

// fillParentTypeKey sets parent_type_key to key on the activities whose parent
// type is typeID and that have none yet.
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

// deleteNotIn deletes the activities from fromDay to toDay
// (inclusive) whose IDs are not in keep, with their splits, and returns the
// deleted IDs. Their split failures are the sync's to clear.
func deleteNotIn(ctx context.Context, database *db.DB, fromDay, toDay string, keep []int64) (deleted []int64, err error) {
	err = database.InTx(ctx, func(tx *sql.Tx) error {
		ids, err := getIDsBetween(ctx, tx, fromDay, toDay)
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
			deleted = append(deleted, id)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("delete activities %s to %s: %w", fromDay, toDay, err)
	}
	return deleted, nil
}

func getIDsBetween(ctx context.Context, tx *sql.Tx, fromDay, toDay string) ([]int64, error) {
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

func getLatest(ctx context.Context, database *db.DB, limit int) ([]Activity, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT `+activityColumns+`
		FROM activities ORDER BY day DESC, start_local DESC, id DESC LIMIT ?`,
		limit,
	)
	return db.ScanAll(rows, err, scanActivity)
}

// activityColumns lists, in scanActivity's order, every column but raw.
const activityColumns = `id, start_local, day, type_key, type_id, parent_type_id, parent_type_key,
	name, distance_m, duration_s, avg_hr`

// GetCountsByType returns how many activities are stored per type key.
func GetCountsByType(ctx context.Context, database *db.DB) (map[string]int, error) {
	counts, err := db.CountBy(ctx, database.SQL(), `SELECT type_key, COUNT(*) FROM activities GROUP BY type_key`)
	if err != nil {
		return nil, fmt.Errorf("count activities: %w", err)
	}
	return counts, nil
}

// TypeCount is how many activities are stored under one type key. ParentKey
// is the key of the type's parent (empty for a top-level type).
type TypeCount struct {
	Key       string
	ParentKey string
	Count     int
}

// GetTypes returns every stored activity type key with its count, most
// used first (ties by key).
func GetTypes(ctx context.Context, database *db.DB) ([]TypeCount, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT type_key, MAX(parent_type_key), COUNT(*) FROM activities
		GROUP BY type_key ORDER BY COUNT(*) DESC, type_key`,
	)
	counts, err := db.ScanAll(rows, err, func(rows *sql.Rows) (count TypeCount, err error) {
		err = rows.Scan(&count.Key, &count.ParentKey, &count.Count)
		return count, err
	})
	if err != nil {
		return nil, fmt.Errorf("activity types: %w", err)
	}
	return counts, nil
}

// GetBetween returns the activities from fromDay to toDay (inclusive),
// oldest first, with Raw. An empty typeKey returns every type; otherwise
// activities whose type key or parent type key is typeKey, so "running" also
// returns trail and treadmill runs.
func GetBetween(ctx context.Context, database *db.DB, fromDay, toDay, typeKey string) ([]Activity, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT `+activityColumns+`, raw
		FROM activities
		WHERE day BETWEEN ? AND ? AND (? = '' OR type_key = ? OR parent_type_key = ?)
		ORDER BY day, start_local, id`,
		fromDay,
		toDay,
		typeKey,
		typeKey,
		typeKey,
	)
	found, err := db.ScanAll(rows, err, func(rows *sql.Rows) (Activity, error) {
		var raw string
		activity, err := readActivity(rows, &raw)
		activity.Raw = []byte(raw)
		return activity, err
	})
	if err != nil {
		return nil, fmt.Errorf("activities %s to %s: %w", fromDay, toDay, err)
	}
	return found, nil
}

// GetByID returns one activity with its Raw JSON, or ErrNotFound.
func GetByID(ctx context.Context, database *db.DB, id int64) (Activity, error) {
	var raw string
	row := database.SQL().QueryRowContext(ctx, `SELECT `+activityColumns+`, raw FROM activities WHERE id = ?`, id)
	activity, err := readActivity(row, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Activity{}, fmt.Errorf("activity %d: %w", id, db.ErrNotFound)
	}
	if err != nil {
		return Activity{}, fmt.Errorf("activity %d: %w", id, err)
	}
	activity.Raw = []byte(raw)
	return activity, nil
}

// Delete deletes activity id and its splits; its stored file stays. It returns
// ErrNotFound when no such activity is stored.
func Delete(ctx context.Context, database *db.DB, id int64) error {
	res, err := database.SQL().ExecContext(ctx, `DELETE FROM activities WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete activity %d: %w", id, err)
	}
	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete activity %d: %w", id, err)
	}
	if count == 0 {
		return fmt.Errorf("activity %d: %w", id, db.ErrNotFound)
	}
	return nil
}
