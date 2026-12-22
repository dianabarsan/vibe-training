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

// RefreshActivity queues a refresh of run id: its day synced again, as a sync
// would (see refresh). It returns errNotARun when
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

// refresh syncs the day of run id with the sync's own code, as a catch-up of
// that day (owner, 2026-12-22: a refresh behaves like a sync): the day's
// activities are stored, the ones Garmin no longer lists deleted, and each
// file fetched or removed as a sync would. Run id counts as changed, so its
// file is downloaded even when nothing changed: the button is there to give
// an old run its file. A run deleted while it waited is skipped.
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
	return run.fetchActivities(ctx, day, day, true, id)
}
