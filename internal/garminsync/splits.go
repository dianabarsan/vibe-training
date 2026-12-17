package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// splits fetches the splits of each run that needs them, newest first. A run
// whose splits fail is left for the next sync.
func (run *syncRun) splits(ctx context.Context) error {
	// Runs given up on count as tried, so they don't fill the limit below.
	givenUp, err := GivenUpSplits(ctx, run.database)
	if err != nil {
		return err
	}
	for _, id := range givenUp {
		run.tried[id] = true
	}
	for {
		// Every run tried in this sync may still be listed, so ask for one more.
		ids, err := RunsNeedingSplits(ctx, run.database, len(run.tried)+1)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(ids, func(id int64) bool { return !run.tried[id] })
		if index < 0 {
			return nil
		}
		if err := run.runSplits(ctx, ids[index]); err != nil && !errors.Is(err, errRetryLater) {
			return err
		}
		run.tried[ids[index]] = true
	}
}

// runSplits fetches and stores one run's splits.
func (run *syncRun) runSplits(ctx context.Context, id int64) error {
	item := SplitsItem(id)
	splits, err := FetchSplits(ctx, run.garmin, id)
	switch {
	case errors.Is(err, garminconnect.ErrNoDistance):
		// A treadmill run without a footpod: it has no splits, which is not a failure.
		if err := MarkNoSplits(ctx, run.database, id); err != nil {
			return err
		}
	case err != nil:
		return run.failed(ctx, phaseSplits, item, err)
	default:
		if err := ReplaceSplits(ctx, run.database, id, splits); err != nil {
			return err
		}
		run.savedSplits++
	}
	return ClearFailure(ctx, run.database, item)
}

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

// SplitsItem is the failure item key for fetching a run's splits, as passed
// to RecordFailure and ClearFailure.
func SplitsItem(activityID int64) string {
	return splitsItemPrefix + strconv.FormatInt(activityID, 10)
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

// Splits returns the activity's splits in order.
func Splits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	splits, err := splits(ctx, database, activityID)
	if err != nil {
		return nil, fmt.Errorf("splits of activity %d: %w", activityID, err)
	}
	return splits, nil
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

// FetchSplits asks Garmin for run id's samples and computes its 1 km splits.
// A run without distance gives garminconnect.ErrNoDistance; Garmin's own
// errors come back as they are.
func FetchSplits(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]Split, error) {
	series, err := garmin.Series(ctx, id)
	if err != nil {
		return nil, err
	}
	computed, err := series.Splits(splitMeters)
	if err != nil {
		return nil, err
	}
	return toSplits(computed), nil
}
