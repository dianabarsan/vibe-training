package syncer

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

const triggerActivityRefresh = "activity_refresh"

var errNotARun = errors.New("not a stored run")

// RefreshActivity queues a full refresh of run id: Garmin's list for its day
// and its file again, overwriting what is stored. It returns errNotARun when
// id isn't a stored run, and errNotConnected, errHistoryKeyRejected,
// errHistoryForbidden or errHistoryThrottled when the worker can't take it.
// An id already waiting is not queued twice. The queue lives in memory only.
func (worker *Worker) RefreshActivity(id int64) error {
	activity, err := activities.GetByID(context.Background(), worker.database, id)
	if errors.Is(err, db.ErrNotFound) {
		return errNotARun
	}
	if err != nil {
		return err
	}
	if !activities.IsRun(activity.TypeKey) {
		return errNotARun
	}
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	switch {
	case worker.state == StateNotConnected:
		return errNotConnected
	case worker.state == StateKeyRejected:
		return errHistoryKeyRejected
	case worker.state == StatePermissionsError:
		return errHistoryForbidden
	case worker.state == StateThrottled && worker.now().Before(worker.retryAt):
		return errHistoryThrottled
	}
	if !slices.Contains(worker.refreshes, id) {
		worker.refreshes = append(worker.refreshes, id)
	}
	select {
	case worker.wake <- struct{}{}:
	default: // the worker is already woken
	}
	return nil
}

// takeRefresh removes and returns the oldest waiting refresh.
func (worker *Worker) takeRefresh() (int64, bool) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if len(worker.refreshes) == 0 {
		return 0, false
	}
	id := worker.refreshes[0]
	worker.refreshes = worker.refreshes[1:]
	return id, true
}

// executeRefresh refreshes run id as one run with its own sync_log row.
func (worker *Worker) executeRefresh(ctx context.Context, id int64) {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	worker.begin(stop)
	worker.end(worker.refreshRun(ctx, runCtx, id))
}

// refreshRun records the refresh of run id and returns the state and retry
// time that follow it. Database writes use ctx, so a stopped refresh is
// still recorded.
func (worker *Worker) refreshRun(ctx, runCtx context.Context, id int64) (string, time.Time) {
	syncID, err := startSync(ctx, worker.database, triggerActivityRefresh, false, worker.now(), []string{typeActivities})
	if err != nil {
		worker.log.Error("garmin sync: start refresh", "activity", id, "err", err)
		return StateIdle, time.Time{}
	}
	worker.garmin.ResetRequestCount()
	run := &run{
		database: worker.database,
		garmin:   worker.garmin,
		location: worker.location,
		log:      worker.log,
		now:      worker.now,
		syncID:   syncID,
	}
	err = run.refresh(runCtx, id)
	failures := 0
	if err != nil {
		failures = 1
	} else if err := setResult(ctx, worker.database, syncID, typeActivities, result{success: true}); err != nil {
		worker.log.Error("garmin sync: record success", "type", typeActivities, "err", err)
	}
	return worker.finishRun(ctx, runCtx, run, err, failures)
}

// refresh lists run id's day again and stores the run as Garmin has it now,
// then downloads, stores and reads its file. A run Garmin no longer lists is
// deleted (its file stays) and nothing is downloaded. One that is no longer a
// run loses its file and splits (owner, 2026-12-22). A run deleted while it
// waited is skipped.
func (run *run) refresh(ctx context.Context, id int64) error {
	stored, err := activities.GetByID(ctx, run.database, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	day, err := parseDay(stored.Day)
	if err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, day, day)
	if err != nil {
		return run.failed(ctx, typeActivities, id, err)
	}
	index := slices.IndexFunc(list, func(activity activities.Activity) bool { return activity.ID == id })
	if index < 0 {
		if err := activities.Delete(ctx, run.database, id); err != nil {
			return run.failed(ctx, typeActivities, id, errStore{err})
		}
		return nil
	}
	if _, err := activities.Upsert(ctx, run.database, list[index]); err != nil {
		return run.failed(ctx, typeActivities, id, errStore{err})
	}
	if !activities.IsRun(list[index].TypeKey) {
		if err := activities.RemoveFile(ctx, run.database, id); err != nil {
			return run.failed(ctx, typeActivities, id, errStore{err})
		}
		return nil
	}
	return run.fetchFile(ctx, id, true)
}
