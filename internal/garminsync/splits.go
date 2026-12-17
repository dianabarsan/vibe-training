package garminsync

import (
	"context"
	"errors"
	"slices"
	"strconv"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
)

// splits fetches the splits of each run that needs them, newest first. A run
// whose splits fail is left for the next sync.
func (run *syncRun) splits(ctx context.Context) error {
	// Runs given up on count as tried, so they don't fill the limit below.
	givenUp, err := GetGivenUpSplits(ctx, run.database)
	if err != nil {
		return err
	}
	for _, id := range givenUp {
		run.tried[id] = true
	}
	for {
		// Every run tried in this sync may still be listed, so ask for one more.
		ids, err := activities.GetRunsNeedingSplits(ctx, run.database, len(run.tried)+1)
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
	splits, err := activities.FetchSplits(ctx, run.garmin, id)
	switch {
	case errors.Is(err, garminconnect.ErrNoDistance):
		// A treadmill run without a footpod: it has no splits, which is not a failure.
		if err := activities.MarkNoSplits(ctx, run.database, id); err != nil {
			return err
		}
	case err != nil:
		return run.failed(ctx, phaseSplits, item, err)
	default:
		if err := activities.ReplaceSplits(ctx, run.database, id, splits); err != nil {
			return err
		}
		run.savedSplits++
	}
	return DeleteFailure(ctx, run.database, item)
}

// splitsItemPrefix starts the failure item key of a run's splits. The SQL in
// GetGivenUpSplits reads the run ID after it.
const splitsItemPrefix = "splits:"

// SplitsItem is the failure item key for fetching a run's splits, as passed
// to RecordFailure and DeleteFailure.
func SplitsItem(activityID int64) string {
	return splitsItemPrefix + strconv.FormatInt(activityID, 10)
}
