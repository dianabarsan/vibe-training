package activities

import (
	"context"
	"database/sql"
	"fmt"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// splitMetres is the length of a run's computed splits.
const splitMetres = 1000

// toSplits converts computed splits for the store.
func toSplits(computed []garminconnect.Split) []Split {
	out := make([]Split, 0, len(computed))
	for _, split := range computed {
		out = append(
			out,
			Split{
				Index:     split.Index,
				DistanceM: split.Distance,
				DurationS: split.Duration,
				AvgHR:     split.AvgHeartRate,
				ElevGainM: sql.Null[float64]{V: split.ElevationGain, Valid: true},
				Partial:   split.Partial,
			},
		)
	}
	return out
}

// MarkNoSplits records that a run has no splits to fetch (no distance), so
// GetRunsNeedingSplits stops listing it.
func MarkNoSplits(ctx context.Context, database *db.DB, activityID int64) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		return setNoSplits(ctx, tx, activityID, true)
	})
	if err != nil {
		return fmt.Errorf("mark activity %d as without splits: %w", activityID, err)
	}
	return nil
}

// GetSplits returns the activity's splits in order.
func GetSplits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	splits, err := getSplits(ctx, database, activityID)
	if err != nil {
		return nil, fmt.Errorf("splits of activity %d: %w", activityID, err)
	}
	return splits, nil
}

// GetRunsNeedingSplits returns up to limit runs, newest first, that have no
// splits and no no-splits mark. It does not know about failed fetches: the
// sync skips the runs it gave up on. limit must be positive.
func GetRunsNeedingSplits(ctx context.Context, database *db.DB, limit int) ([]int64, error) {
	if err := db.CheckLimit(limit); err != nil {
		return nil, fmt.Errorf("runs needing splits: %w", err)
	}
	ids, err := getRunsNeedingSplits(ctx, database, limit)
	if err != nil {
		return nil, fmt.Errorf("runs needing splits: %w", err)
	}
	return ids, nil
}

// NeedsSplits reports whether activityID is a stored run with no splits and
// no no-splits mark: a new or changed run, or one whose splits failed before.
func NeedsSplits(ctx context.Context, database *db.DB, activityID int64) (bool, error) {
	needs, err := needsSplits(ctx, database, activityID)
	if err != nil {
		return false, fmt.Errorf("does activity %d need splits: %w", activityID, err)
	}
	return needs, nil
}

// FetchSplits asks Garmin for run id's samples and computes its 1 km splits.
// A run without distance gives garminconnect.ErrNoDistance; Garmin's own
// errors come back as they are.
func FetchSplits(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]Split, error) {
	series, err := garmin.Series(ctx, id)
	if err != nil {
		return nil, err
	}
	computed, err := series.Splits(splitMetres)
	if err != nil {
		return nil, err
	}
	return toSplits(computed), nil
}
