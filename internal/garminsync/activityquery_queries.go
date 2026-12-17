package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// TypeCount is how many activities are stored under one type key. ParentKey
// is the key of the type's parent (empty for a top-level type).
type TypeCount struct {
	Key       string
	ParentKey string
	Count     int
}

// ActivityTypes returns every stored activity type key with its count, most
// used first (ties by key).
func ActivityTypes(ctx context.Context, database *db.DB) ([]TypeCount, error) {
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

// ActivitiesBetween returns the activities from fromDay to toDay (inclusive),
// oldest first, with Raw. An empty typeKey returns every type; otherwise
// activities whose type key or parent type key is typeKey, so "running" also
// returns trail and treadmill runs.
func ActivitiesBetween(ctx context.Context, database *db.DB, fromDay, toDay, typeKey string) ([]Activity, error) {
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

// Activity returns one activity with its Raw JSON, or ErrNotFound.
func ActivityByID(ctx context.Context, database *db.DB, id int64) (Activity, error) {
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
