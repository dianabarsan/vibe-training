package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// splitsItemPrefix starts the failure item key of a run's splits. The SQL in
// RunsNeedingSplits builds the same key, so the two must match.
const splitsItemPrefix = "splits:"

// SplitsItem is the failure item key for fetching a run's splits, as passed
// to RecordFailure and ClearFailure.
func SplitsItem(activityID int64) string {
	return splitsItemPrefix + strconv.FormatInt(activityID, 10)
}

// errUnknownActivity is returned when a split operation names no stored activity.
var errUnknownActivity = errors.New("unknown activity")

// Split is one computed split of a run. Partial marks the last, shorter one.
// ElevGainM is not Valid for splits stored before elevation was kept.
type Split struct {
	Index     int
	DistanceM float64
	DurationS float64
	AvgHR     float64
	ElevGainM sql.Null[float64]
	Partial   bool
}

// ReplaceSplits stores splits as the activity's only splits. No splits at all
// marks the activity as having none, as MarkNoSplits does, so it isn't
// fetched again on every sync.
func ReplaceSplits(ctx context.Context, database *db.DB, activityID int64, splits []Split) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		if err := setNoSplits(ctx, tx, activityID, len(splits) == 0); err != nil {
			return err
		}
		for _, split := range splits {
			if _, err := tx.ExecContext(
				ctx,
				`
				INSERT INTO splits (activity_id, idx, distance_m, duration_s, avg_hr, elev_gain_m, partial)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				activityID,
				split.Index,
				split.DistanceM,
				split.DurationS,
				split.AvgHR,
				split.ElevGainM,
				split.Partial,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("replace splits of activity %d: %w", activityID, err)
	}
	return nil
}

// MarkNoSplits records that a run has no splits to fetch (no distance), so
// RunsNeedingSplits stops listing it.
func MarkNoSplits(ctx context.Context, database *db.DB, activityID int64) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		return setNoSplits(ctx, tx, activityID, true)
	})
	if err != nil {
		return fmt.Errorf("mark activity %d as without splits: %w", activityID, err)
	}
	return nil
}

// setNoSplits deletes the activity's splits and sets its no-splits mark.
func setNoSplits(ctx context.Context, tx *sql.Tx, activityID int64, noSplits bool) error {
	res, err := tx.ExecContext(ctx, `UPDATE activities SET no_splits = ? WHERE id = ?`, noSplits, activityID)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errUnknownActivity
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM splits WHERE activity_id = ?`, activityID)
	return err
}

// Splits returns the activity's splits in order.
func Splits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	splits, err := splits(ctx, database, activityID)
	if err != nil {
		return nil, fmt.Errorf("splits of activity %d: %w", activityID, err)
	}
	return splits, nil
}

func splits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT idx, distance_m, duration_s, avg_hr, elev_gain_m, partial
		FROM splits WHERE activity_id = ? ORDER BY idx`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	var splits []Split
	for rows.Next() {
		var split Split
		if err := rows.Scan(&split.Index, &split.DistanceM, &split.DurationS, &split.AvgHR, &split.ElevGainM, &split.Partial); err != nil {
			return nil, err
		}
		splits = append(splits, split)
	}
	return splits, rows.Err()
}

// RunsNeedingSplits returns up to limit runs, newest first, that have no
// splits, no no-splits mark and no skipped splits failure. limit must be
// positive.
func RunsNeedingSplits(ctx context.Context, database *db.DB, limit int) ([]int64, error) {
	if err := db.CheckLimit(limit); err != nil {
		return nil, fmt.Errorf("runs needing splits: %w", err)
	}
	ids, err := runsNeedingSplits(ctx, database, limit)
	if err != nil {
		return nil, fmt.Errorf("runs needing splits: %w", err)
	}
	return ids, nil
}

func runsNeedingSplits(ctx context.Context, database *db.DB, limit int) ([]int64, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT a.id FROM activities a
		WHERE `+runningFilter+`
			AND NOT a.no_splits
			AND NOT EXISTS (SELECT 1 FROM splits sp WHERE sp.activity_id = a.id)
			AND NOT EXISTS (
				SELECT 1 FROM sync_failures f
				WHERE f.item = ? || a.id AND f.attempts >= ?)
		ORDER BY a.day DESC, a.start_local DESC, a.id DESC
		LIMIT ?`,
		splitsItemPrefix,
		MaxAttempts,
		limit,
	)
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

// SplitCounts returns how many runs have their splits settled (stored or
// marked as having none) out of all stored runs.
func SplitCounts(ctx context.Context, database *db.DB) (done, total int, err error) {
	err = database.SQL().QueryRowContext(
		ctx,
		`
		SELECT
			COALESCE(SUM(CASE WHEN a.no_splits
				OR EXISTS (SELECT 1 FROM splits sp WHERE sp.activity_id = a.id)
				THEN 1 ELSE 0 END), 0),
			COUNT(*)
		FROM activities a WHERE `+runningFilter,
	).Scan(&done, &total)
	if err != nil {
		return 0, 0, fmt.Errorf("count splits: %w", err)
	}
	return done, total, nil
}
