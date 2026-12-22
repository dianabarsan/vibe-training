package activities

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// errUnknownActivity is returned when a split operation names no stored activity.
var errUnknownActivity = errors.New("unknown activity")

// Split is one split of a run: a watch lap, or a kilometre of a longer one.
// ElevGainM is not Valid for splits stored before elevation was kept.
type Split struct {
	Index     int
	DistanceM float64
	DurationS float64
	AvgHR     float64
	ElevGainM sql.Null[float64]
}

// ReplaceSplits stores splits as the activity's only splits. No splits at all
// marks the activity as having none (no_splits).
func ReplaceSplits(ctx context.Context, database *db.DB, activityID int64, splits []Split) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		return replaceSplits(ctx, tx, activityID, splits)
	})
	if err != nil {
		return fmt.Errorf("replace splits of activity %d: %w", activityID, err)
	}
	return nil
}

// replaceSplits is ReplaceSplits inside the caller's transaction.
func replaceSplits(ctx context.Context, tx *sql.Tx, activityID int64, splits []Split) error {
	if err := setNoSplits(ctx, tx, activityID, len(splits) == 0); err != nil {
		return err
	}
	for _, split := range splits {
		if _, err := tx.ExecContext(
			ctx,
			`
			INSERT INTO splits (activity_id, idx, distance_m, duration_s, avg_hr, elev_gain_m)
			VALUES (?, ?, ?, ?, ?, ?)`,
			activityID,
			split.Index,
			split.DistanceM,
			split.DurationS,
			split.AvgHR,
			split.ElevGainM,
		); err != nil {
			return err
		}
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

func getSplits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT idx, distance_m, duration_s, avg_hr, elev_gain_m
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
		if err := rows.Scan(&split.Index, &split.DistanceM, &split.DurationS, &split.AvgHR, &split.ElevGainM); err != nil {
			return nil, err
		}
		splits = append(splits, split)
	}
	return splits, rows.Err()
}

// GetSplitCounts returns how many runs have their splits settled (stored or
// marked as having none) out of all stored runs.
func GetSplitCounts(ctx context.Context, database *db.DB) (done, total int, err error) {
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
