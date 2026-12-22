package syncer

import (
	"context"
	"errors"
	"slices"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
)

// fetchActivities fetches the activities from from to to (both included) and
// stores them; deleteMissing also deletes stored ones Garmin no longer lists
// (catch-up and fetch history). Then each run that is new or changed, or
// whose file was never read into splits, gets its file (fetchFiles).
func (run *run) fetchActivities(ctx context.Context, from, to time.Time, deleteMissing bool) error {
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, from, to)
	if err != nil {
		return run.failed(ctx, typeActivities, 0, err)
	}
	changed, err := run.storeActivities(ctx, from, to, list, deleteMissing)
	if err != nil {
		return run.failed(ctx, typeActivities, 0, errStore{err})
	}
	return run.fetchFiles(ctx, list, changed)
}

// storeActivities stores list, deleting the activities missing from it when
// deleteMissing is set, and returns the ids that are new or changed.
func (run *run) storeActivities(ctx context.Context, from, to time.Time, list []activities.Activity, deleteMissing bool) ([]int64, error) {
	if deleteMissing {
		return activities.ReplaceBetween(ctx, run.database, formatDay(from), formatDay(to), list)
	}
	var changed []int64
	for _, activity := range list {
		isChanged, err := activities.Upsert(ctx, run.database, activity)
		if err != nil {
			return nil, err
		}
		if isChanged {
			changed = append(changed, activity.ID)
		}
	}
	return changed, nil
}

// fetchFiles gets the file of each run in list that is in changed or still
// needs one. A failed run doesn't stop the others: the errors come back
// together. A throttle, a rejected key or a denied access ends it at once.
// A download Garmin rejects (rejected) and a file that can't be read are
// recorded without failing the type; their run gets no splits.
func (run *run) fetchFiles(ctx context.Context, list []activities.Activity, changed []int64) error {
	var failures []error
	for _, activity := range list {
		if !activities.IsRun(activity.TypeKey) {
			continue
		}
		needs := slices.Contains(changed, activity.ID)
		if !needs {
			var err error
			needs, err = activities.NeedsFile(ctx, run.database, activity.ID)
			if err != nil {
				failures = append(failures, run.failed(ctx, typeActivities, activity.ID, errStore{err}))
				continue
			}
		}
		if !needs {
			continue
		}
		err := run.fetchFile(ctx, activity.ID)
		if endsRun(err) {
			return err
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// fetchFile downloads, stores and parses activity id's file and stores its
// splits. It returns the recorded error, or nil (also for a file that can't
// be read, which is recorded as parse_failed).
func (run *run) fetchFile(ctx context.Context, id int64) error {
	zipped, err := activities.FetchFile(ctx, run.garmin, id)
	if err != nil {
		return run.rejected(ctx, id, err)
	}
	if err := activities.StoreFile(ctx, run.database, id, zipped, run.now()); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	splits, parseErr := activities.ParseLaps(zipped)
	if err := activities.ReplaceSplits(ctx, run.database, id, splits); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	if parseErr != nil {
		// Recorded only: a file that can't be read doesn't fail the type.
		_ = run.failed(ctx, typeActivities, id, errParse{parseErr})
	}
	return nil
}

// rejected handles a failed download of activity id. A throttle or a stop
// is only recorded, so the run is downloaded again later. Any other failure
// is Garmin rejecting the file (owner, 2026-12-22): the run gets a row with
// a NULL file and no splits, so it isn't downloaded again until it changes,
// and the error is recorded without failing the type. A rejected key or a
// denied access still ends the run.
func (run *run) rejected(ctx context.Context, id int64, err error) error {
	if errors.Is(err, garminconnect.ErrRateLimited) || ctx.Err() != nil {
		return run.failed(ctx, typeActivities, id, err)
	}
	if storeErr := activities.StoreFile(ctx, run.database, id, nil, run.now()); storeErr != nil {
		return run.failed(ctx, typeActivities, id, errStore{storeErr})
	}
	if storeErr := activities.ReplaceSplits(ctx, run.database, id, nil); storeErr != nil {
		return run.failed(ctx, typeActivities, id, errStore{storeErr})
	}
	recorded := run.failed(ctx, typeActivities, id, err)
	if endsRun(recorded) {
		return recorded
	}
	return nil
}
