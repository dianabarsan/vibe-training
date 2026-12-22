package syncer

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
)

// fetchActivities fetches the activities from from to to (both included) and
// stores them; deleteMissing also deletes stored ones Garmin no longer lists
// (catch-up and fetch history). Then each run that is new or changed, or
// whose file was never read into splits, gets its file (fetchFiles). The
// selected ids (a run refresh) count as changed.
func (run *run) fetchActivities(ctx context.Context, from, to time.Time, deleteMissing bool, selected ...int64) error {
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, from, to)
	if err != nil {
		return run.failed(ctx, typeActivities, 0, err)
	}
	changed, err := run.storeActivities(ctx, from, to, list, deleteMissing)
	if err != nil {
		return run.failed(ctx, typeActivities, 0, errStore{err})
	}
	return run.fetchFiles(ctx, list, append(changed, selected...))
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
// needs one, and removes the file and splits of a changed activity that is
// not a run (owner, 2026-12-22). A failed activity doesn't stop the others:
// the errors come back together. A throttle, a rejected key or a denied
// access ends it at once. A download Garmin rejects (rejected) and a file
// that can't be read are recorded without failing the type; their run gets
// no splits.
func (run *run) fetchFiles(ctx context.Context, list []activities.Activity, changed []int64) error {
	var failures []error
	for _, activity := range list {
		isChanged := slices.Contains(changed, activity.ID)
		if !activities.IsRun(activity.TypeKey) {
			if !isChanged {
				continue
			}
			if err := activities.RemoveFile(ctx, run.database, activity.ID); err != nil {
				failures = append(failures, run.failed(ctx, typeActivities, activity.ID, errStore{err}))
			}
			continue
		}
		needs := isChanged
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

// fetchFile downloads and parses activity id's file and stores it with its
// splits. It returns the recorded error, or nil. A file that can't be read is
// handled like a rejected download (owner, 2026-12-22), recorded as
// parse_failed.
func (run *run) fetchFile(ctx context.Context, id int64) error {
	zipped, err := activities.FetchFile(ctx, run.garmin, id)
	if err != nil {
		return run.rejected(ctx, id, err)
	}
	splits, err := activities.ParseLaps(zipped)
	if err != nil {
		return run.rejected(ctx, id, errParse{err})
	}
	if err := activities.StoreFile(ctx, run.database, id, zipped, run.now()); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	if err := activities.ReplaceSplits(ctx, run.database, id, splits); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	return nil
}

// rejected handles a failed download of activity id, or a file that can't be
// read. A throttle, a rejected key, a denied access or a stop is only
// recorded (the first three end the run), so the run is downloaded again
// later. Any other failure is Garmin rejecting the file (owner, 2026-12-22).
// The stored file and the splits stay in sync: a file already stored is kept
// and its splits read from it again (a change cleared them), and a run with
// no file gets a NULL file row and no splits. Either way it isn't downloaded
// again until it changes, and the error is recorded without failing the type.
func (run *run) rejected(ctx context.Context, id int64, err error) error {
	if _, ends := classify(err); ends != nil || ctx.Err() != nil {
		return run.failed(ctx, typeActivities, id, err)
	}
	stored, storeErr := activities.StoredFile(ctx, run.database, id)
	if storeErr != nil {
		return run.failed(ctx, typeActivities, id, errStore{storeErr})
	}
	var splits []activities.Split
	if stored != nil {
		var parseErr error
		if splits, parseErr = activities.ParseLaps(stored); parseErr != nil {
			stored = nil // a stored file that can't be read is no file
		}
	}
	if stored == nil {
		if storeErr := activities.StoreFile(ctx, run.database, id, nil, run.now()); storeErr != nil {
			return run.failed(ctx, typeActivities, id, errStore{storeErr})
		}
	}
	if storeErr := activities.ReplaceSplits(ctx, run.database, id, splits); storeErr != nil {
		return run.failed(ctx, typeActivities, id, errStore{storeErr})
	}
	_ = run.failed(ctx, typeActivities, id, err) // recorded only: a rejection doesn't fail the type
	return nil
}
