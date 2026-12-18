package syncer

import (
	"context"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
)

// fetchActivities fetches the activities from from to to (both included) and
// stores them; deleteMissing also deletes stored ones Garmin no longer lists
// (catch-up and fetch history). It fetches no splits: Garmin removed the
// activity details endpoint they came from (owner, 2026-12-18).
func (run *run) fetchActivities(ctx context.Context, from, to time.Time, deleteMissing bool) error {
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, from, to)
	if err != nil {
		return run.failed(ctx, typeActivities, err)
	}
	if err := run.storeActivities(ctx, from, to, list, deleteMissing); err != nil {
		return run.failed(ctx, typeActivities, errStore{err})
	}
	return nil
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
