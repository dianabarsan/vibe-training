package syncer

import (
	"context"
	"errors"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
)

// fetchActivities fetches the activities from from to to (both included) and
// stores them; deleteMissing also deletes stored ones Garmin no longer lists
// (catch-up and fetch history). Then every run that has no splits yet (new,
// changed, or whose splits failed before) gets them. A failed splits request
// doesn't stop the others: the errors come back together at the end. An error
// that ends the run returns at once.
func (run *run) fetchActivities(ctx context.Context, from, to time.Time, deleteMissing bool) error {
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, from, to)
	if err != nil {
		return run.failed(ctx, typeActivities, 0, err)
	}
	if err := run.storeActivities(ctx, from, to, list, deleteMissing); err != nil {
		return run.failed(ctx, typeActivities, 0, errStore{err})
	}
	var failures []error
	for _, activity := range list {
		if err := run.fetchSplits(ctx, activity.ID); err != nil {
			if endsRun(err) {
				return err
			}
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// storeActivities stores list, deleting the activities missing from it when
// deleteMissing is set.
func (run *run) storeActivities(ctx context.Context, from, to time.Time, list []activities.Activity, deleteMissing bool) error {
	if deleteMissing {
		_, err := activities.ReplaceBetween(ctx, run.database, formatDay(from), formatDay(to), list)
		return err
	}
	for _, activity := range list {
		if _, err := activities.Upsert(ctx, run.database, activity); err != nil {
			return err
		}
	}
	return nil
}

// fetchSplits fetches and stores activity id's splits when it is a run that
// has none yet.
func (run *run) fetchSplits(ctx context.Context, id int64) error {
	needs, err := activities.NeedsSplits(ctx, run.database, id)
	if err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	if !needs {
		return nil
	}
	splits, err := activities.FetchSplits(ctx, run.garmin, id)
	if errors.Is(err, garminconnect.ErrNoDistance) {
		if err := activities.MarkNoSplits(ctx, run.database, id); err != nil {
			return run.failed(ctx, typeActivities, id, errStore{err})
		}
		return nil
	}
	if err != nil {
		return run.failed(ctx, typeActivities, id, err)
	}
	if err := activities.ReplaceSplits(ctx, run.database, id, splits); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	return nil
}
