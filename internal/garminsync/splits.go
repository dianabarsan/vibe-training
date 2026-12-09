package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// splits fetches the splits of each run that needs them, newest first. A run
// whose splits fail is left for the next sync.
func (run *syncRun) splits(ctx context.Context) error {
	for {
		// Every run tried in this sync may still be listed, so ask for one more.
		ids, err := run.store.RunsNeedingSplits(ctx, len(run.tried)+1)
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
	item := store.SplitsItem(id)
	series, err := run.garmin.Series(ctx, id)
	var splits []garminconnect.Split
	if err == nil {
		splits, err = series.Splits(splitMeters)
	}
	switch {
	case errors.Is(err, garminconnect.ErrNoDistance):
		// A treadmill run without a footpod: it has no splits, which is not a failure.
		if err := run.store.MarkNoSplits(ctx, id); err != nil {
			return err
		}
	case err != nil:
		return run.failed(ctx, phaseSplits, item, err)
	default:
		if err := run.store.ReplaceSplits(ctx, id, toSplits(splits)); err != nil {
			return err
		}
		run.savedSplits++
	}
	return run.store.ClearFailure(ctx, item)
}

// toSplits converts computed splits for the store.
func toSplits(computed []garminconnect.Split) []store.Split {
	out := make([]store.Split, 0, len(computed))
	for _, split := range computed {
		out = append(
			out,
			store.Split{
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
