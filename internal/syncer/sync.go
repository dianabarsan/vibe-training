package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// executeSync is one normal sync: it plans the jobs, fetches each in order
// and records how it ended. Stop cancels it; a shutdown (ctx ending) leaves
// its row open for the next start to close.
func (worker *Worker) executeSync(ctx context.Context, trigger string) {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	worker.begin(stop)
	worker.end(worker.syncJobs(ctx, runCtx, trigger))
}

// syncJobs runs the sync and returns the state and retry time that follow it.
// Database writes use ctx, so a stopped sync is still recorded.
func (worker *Worker) syncJobs(ctx, runCtx context.Context, trigger string) (string, time.Time) {
	startAt := worker.now()
	today := dayOf(startAt, worker.location)
	jobs, err := worker.planSync(ctx, today)
	if err != nil {
		worker.log.Error("garmin sync: plan", "err", err)
		return StateIdle, time.Time{}
	}
	if len(jobs) == 0 {
		return StateIdle, time.Time{}
	}
	types := make([]string, 0, len(jobs))
	catchup := false
	for _, job := range jobs {
		types = append(types, job.itemType)
		catchup = catchup || job.catchup
	}
	syncID, err := startSync(ctx, worker.database, trigger, catchup, startAt, types)
	if err != nil {
		worker.log.Error("garmin sync: start", "err", err)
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
	for _, job := range jobs {
		err := run.fetch(runCtx, job)
		if err == nil {
			if err := setResult(ctx, worker.database, syncID, job.itemType, result{success: true}); err != nil {
				worker.log.Error("garmin sync: record success", "type", job.itemType, "err", err)
			}
			continue
		}
		failures++
		if endsRun(err) || runCtx.Err() != nil {
			ended = err
			break
		}
	}
	return worker.finishRun(ctx, runCtx, run, ended, failures)
}

// planSync reads each type's history and plans the jobs for today.
func (worker *Worker) planSync(ctx context.Context, today time.Time) ([]job, error) {
	start := dayStart(today, worker.location)
	histories := map[string]typeHistory{}
	for _, itemType := range itemTypes {
		history, err := getTypeHistory(ctx, worker.database, itemType, start)
		if err != nil {
			return nil, err
		}
		histories[itemType] = history
	}
	hrvToday, err := health.HasDay(ctx, worker.database, health.TypeHRV, formatDay(today))
	if err != nil {
		return nil, err
	}
	return planJobs(today, worker.location, histories, hrvToday), nil
}

// fetch runs one job.
func (run *run) fetch(ctx context.Context, job job) error {
	if job.itemType == typeActivities {
		return run.fetchActivities(ctx, job.from, job.to, job.catchup)
	}
	return run.fetchHealth(ctx, job.itemType, job.from, job.to)
}

// finishRun records how the run ended and returns the state that follows.
// ended is the error that stopped the jobs early, nil when all ran.
func (worker *Worker) finishRun(ctx, runCtx context.Context, run *run, ended error, failures int) (string, time.Time) {
	if ctx.Err() != nil {
		return StateIdle, time.Time{} // shutting down: the next start closes the row
	}
	state, retryAt := StateIdle, time.Time{}
	outcome, errorID, retry := outcomeFailed, int64(0), false
	switch {
	case errors.Is(ended, errThrottled):
		state, retryAt, retry = StateThrottled, worker.now().Add(throttleWait), true
	case errors.Is(ended, errKeyRejected):
		state, errorID = StateKeyRejected, run.errorID
	case errors.Is(ended, errForbidden):
		state, errorID = StatePermissionsError, run.errorID
	case runCtx.Err() != nil:
		outcome, retry = outcomeStopped, true
	case failures == 0:
		outcome = outcomeDone
	}
	if retry {
		if err := retryFailed(ctx, worker.database, run.syncID); err != nil {
			worker.log.Error("garmin sync: mark retry", "sync", run.syncID, "err", err)
		}
	}
	if err := finishSync(ctx, worker.database, run.syncID, outcome, worker.now(), errorID); err != nil {
		worker.log.Error("garmin sync: finish", "sync", run.syncID, "err", err)
	}
	return state, retryAt
}
