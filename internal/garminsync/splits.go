package garminsync

import (
	"errors"
	"slices"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// splits fetches the splits of each run that needs them, newest first. A run
// whose splits fail is left for the next sync.
func (r *syncRun) splits() error {
	for {
		// Every run tried in this sync may still be listed, so ask for one more.
		ids, err := r.w.st.RunsNeedingSplits(r.ctx, len(r.tried)+1)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ids, func(id int64) bool { return !r.tried[id] })
		if i < 0 {
			return nil
		}
		if err := r.runSplits(ids[i]); err != nil && !errors.Is(err, errRetryLater) {
			return err
		}
		r.tried[ids[i]] = true
	}
}

// runSplits fetches and stores one run's splits.
func (r *syncRun) runSplits(id int64) error {
	item := store.SplitsItem(id)
	series, err := r.w.g.Series(r.ctx, id)
	var splits []garminconnect.Split
	if err == nil {
		splits, err = series.Splits(splitMeters)
	}
	switch {
	case errors.Is(err, garminconnect.ErrNoDistance):
		// A treadmill run without a footpod: it has no splits, which is not a failure.
		if err := r.w.st.MarkNoSplits(r.ctx, id); err != nil {
			return err
		}
	case err != nil:
		return r.failed(phaseSplits, item, err)
	default:
		if err := r.w.st.ReplaceSplits(r.ctx, id, toSplits(splits)); err != nil {
			return err
		}
	}
	return r.w.st.ClearFailure(r.ctx, item)
}

// toSplits converts computed splits for the store.
func toSplits(in []garminconnect.Split) []store.Split {
	out := make([]store.Split, 0, len(in))
	for _, s := range in {
		out = append(out, store.Split{
			Index:     s.Index,
			DistanceM: s.Distance,
			DurationS: s.Duration,
			AvgHR:     s.AvgHeartRate,
			Partial:   s.Partial,
		})
	}
	return out
}
