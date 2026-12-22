package syncer

import (
	"context"
	"errors"
	"time"
)

// triggerFetchHistory is sync_log.trigger of a fetch history run and of the
// catch-up row it adds when it finishes.
const triggerFetchHistory = "fetch_history"

// FetchHistory's errors.
var (
	errHistoryRunning  = errors.New("a fetch history is already running")
	errNothingToResume = errors.New("there is no fetch history to resume")
	// The worker can't take a run now (owner, 2026-12-18).
	errHistoryThrottled   = errors.New("garmin throttled the last run; try again after the retry time")
	errHistoryKeyRejected = errors.New("garmin rejected the API key")
	errHistoryForbidden   = errors.New("garmin denied access to data")
	errNotConnected       = errors.New("no garmin key is configured")
	errSyncQueued         = errors.New("a sync is waiting to start")
)

// historyRequest is an asked-for fetch history.
type historyRequest struct {
	from   time.Time // ignored when resume
	resume bool
}

// FetchHistory queues a fetch history run. resume = false adds a request to
// fetch from from (a day) to today; earlier requests stay. resume = true goes
// on from the newest request's checkpoints, unless it has ended. It returns
// an error, and writes nothing, when the worker can't take the run now or
// there is nothing to resume.
func (worker *Worker) FetchHistory(from time.Time, resume bool) error {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if err := worker.refuseHistoryLocked(); err != nil {
		return err
	}
	ctx := context.Background()
	if resume {
		rows, err := getHistory(ctx, worker.database)
		if err != nil {
			return err
		}
		if !unfinished(rows) {
			return errNothingToResume
		}
	} else if err := startFetchHistory(ctx, worker.database, worker.now(), from, dayOf(worker.now(), worker.location)); err != nil {
		return err
	}
	// The queue is empty (checked above) and only callers holding the mutex
	// send, so this doesn't block.
	worker.requests <- request{trigger: triggerFetchHistory, history: &historyRequest{from: from, resume: resume}}
	return nil
}

// refuseHistoryLocked returns why the worker can't take a fetch history now,
// or nil. worker.mutex must be held.
func (worker *Worker) refuseHistoryLocked() error {
	switch worker.state {
	case StateNotConnected:
		return errNotConnected
	case StateKeyRejected:
		return errHistoryKeyRejected
	case StatePermissionsError:
		return errHistoryForbidden
	case StateSyncing:
		return errHistoryRunning
	case StateThrottled:
		if worker.now().Before(worker.retryAt) {
			return errHistoryThrottled
		}
	}
	select {
	case queued := <-worker.requests:
		worker.requests <- queued // only a peek: put it back
		if queued.history != nil {
			return errHistoryRunning
		}
		return errSyncQueued
	default:
		return nil
	}
}

// executeFetchHistory is one fetch history run: a sync_log row (catchup =
// false) with a detail row per type not finished, then the month walk. When
// every type is done it adds the catch-up row the sync needs. A throttle ends
// it without a new run: the user resumes it.
func (worker *Worker) executeFetchHistory(ctx context.Context, _ historyRequest) {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	worker.begin(stop)
	worker.end(worker.walkHistory(ctx, runCtx))
}

// walkHistory runs the fetch history and returns the state that follows.
func (worker *Worker) walkHistory(ctx, runCtx context.Context) (string, time.Time) {
	rows, err := getHistory(ctx, worker.database)
	if err != nil {
		worker.log.Error("garmin sync: read fetch history", "err", err)
		return StateIdle, time.Time{}
	}
	if !unfinished(rows) {
		return StateIdle, time.Time{}
	}
	startAt := worker.now()
	today := dayOf(startAt, worker.location)
	var open []historyRow
	var types []string
	for _, row := range rows {
		if !row.checkpoint.After(historyEnd(row, today)) {
			open = append(open, row)
			types = append(types, row.itemType)
		}
	}
	syncID, err := startSync(ctx, worker.database, triggerFetchHistory, false, startAt, types)
	if err != nil {
		worker.log.Error("garmin sync: start fetch history", "err", err)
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
	failures := 0
	var ended error
	for _, row := range open {
		err := run.walkMonths(ctx, runCtx, row, historyEnd(row, today))
		if err == nil {
			if err := setResult(ctx, worker.database, syncID, row.itemType, result{success: true}); err != nil {
				worker.log.Error("garmin sync: record success", "type", row.itemType, "err", err)
			}
			continue
		}
		failures++
		if endsRun(err) || runCtx.Err() != nil {
			ended = err
			break
		}
	}
	state, retryAt := worker.finishRun(ctx, runCtx, run, ended, failures)
	if ended == nil && failures == 0 && ctx.Err() == nil {
		if err := finishFetchHistory(ctx, worker.database, rows[0].id, worker.now(), rows[0].to, worker.location); err != nil {
			worker.log.Error("garmin sync: finish fetch history", "err", err)
		}
	}
	return state, retryAt
}

// unfinished reports whether rows (the newest request's) can still run: the
// request exists and hasn't ended.
func unfinished(rows []historyRow) bool {
	return len(rows) > 0 && !rows[0].ended
}

// historyEnd is the last day row's type fetches: today for activities, the
// day the fetch history was asked for the health types.
func historyEnd(row historyRow, today time.Time) time.Time {
	if row.itemType == typeActivities {
		return today
	}
	return row.to
}

// walkMonths fetches row's type one calendar month at a time from its
// checkpoint to end, moving the checkpoint after each stored month. Fetches
// use runCtx; the checkpoint is written with ctx.
func (run *run) walkMonths(ctx, runCtx context.Context, row historyRow, end time.Time) error {
	for from := row.checkpoint; !from.After(end); {
		to := monthEnd(from)
		if to.After(end) {
			to = end
		}
		if err := run.fetch(runCtx, job{itemType: row.itemType, from: from, to: to, catchup: true}); err != nil {
			return err
		}
		from = to.AddDate(0, 0, 1)
		if err := setCheckpoint(ctx, run.database, row.id, row.itemType, from); err != nil {
			return run.failed(ctx, row.itemType, 0, errStore{err})
		}
	}
	return nil
}
