package garminsync

import (
	"context"
	"encoding/json"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

// Sync outcomes, as recorded in the syncs table.
const (
	outcomeDone    = "done"
	outcomeStopped = "stopped_by_user"
	outcomeFailed  = "failed"
)

// Sync error codes, as recorded in the errors table.
const (
	codeThrottled   = "throttled"
	codeFailed      = "failed"
	codeKeyRejected = "key_rejected"
	codeStore       = "store"
	codeInterrupted = "interrupted"
)

// errorTypeSync is the errors table type of sync errors.
const errorTypeSync = "sync"

// closeCrashedSyncs marks the syncs still open from before the restart as
// failed: the server stopped without closing them.
func (worker *Worker) closeCrashedSyncs(ctx context.Context) {
	open, err := worker.database.OpenSyncs(ctx)
	if err != nil {
		worker.logUnlessStopped(ctx, "garmin sync: read open syncs", err)
		return
	}
	for _, id := range open {
		errorID := worker.recordError(
			ctx,
			errorlog.Error{
				At:      worker.now(),
				Type:    errorTypeSync,
				Code:    codeInterrupted,
				Message: "server crashed during sync",
				LinkID:  id,
			},
		)
		worker.closeSync(ctx, id, db.SyncEnd{Outcome: outcomeFailed, ErrorID: errorID, DurationUnknown: true})
	}
}

// recordStart opens run's syncs row and reports whether it could. A sync
// that extends the history is recorded as TriggerFetchYear, whatever asked
// for it. If the row can't be opened, the request is kept for the next sync.
func (worker *Worker) recordStart(ctx context.Context, run *syncRun, trigger string, request syncRequest) bool {
	if request.extend {
		trigger = TriggerFetchYear
	}
	id, err := worker.database.StartSync(ctx, trigger, run.now())
	if err != nil {
		worker.logUnlessStopped(ctx, "garmin sync: record sync start", err)
		worker.keepRequest(request)
		return false
	}
	run.syncID = id
	return true
}

// closeSync closes the syncs row id with end, stamped now.
func (worker *Worker) closeSync(ctx context.Context, id int64, end db.SyncEnd) {
	end.EndedAt = worker.now()
	if err := worker.database.FinishSync(ctx, id, end); err != nil {
		worker.log.Error("garmin sync: record sync end", "sync", id, "err", err)
	}
}

// recordError stores syncError and returns its id, or 0 if it could not be
// stored.
func (worker *Worker) recordError(ctx context.Context, syncError errorlog.Error) int64 {
	id, err := errorlog.Add(ctx, worker.database.SQL(), syncError)
	if err != nil {
		worker.log.Error("garmin sync: record error", "code", syncError.Code, "err", err)
		return 0
	}
	return id
}

// setWindow sets the days the run fetches: from the earlier phase's first day
// to today. A corrupt mark leaves the window unset; the pass reports it.
func (run *syncRun) setWindow() {
	from := run.today
	for _, phase := range []*phase{run.activities, run.health} {
		first, err := run.firstDay(*phase.mark)
		if err != nil {
			return
		}
		if first.Before(from) {
			from = first
		}
	}
	run.fromDay, run.toDay = formatDay(from), formatDay(run.today)
}

// end returns the run's syncs row end with outcome and errorID.
func (run *syncRun) end(outcome string, errorID int64) db.SyncEnd {
	return db.SyncEnd{
		FromDay:    run.fromDay,
		ToDay:      run.toDay,
		Outcome:    outcome,
		ErrorID:    errorID,
		Activities: len(run.savedActivities),
		HealthDays: len(run.savedDays),
		Splits:     run.savedSplits,
	}
}

// keyRejected logs and records a rejected key and returns errKeyRejected.
func (run *syncRun) keyRejected(ctx context.Context, phaseName, item string, err error) error {
	run.log.Error("garmin sync: Garmin rejected the API key; fix GARMIN_API_KEY and restart", "err", err)
	detail := itemDetail{Phase: phaseName, Item: item, RequestsSoFar: run.garmin.RequestCount()}
	run.stopErrorID = run.recordError(
		ctx,
		codeKeyRejected,
		"Garmin rejected the API key; fix GARMIN_API_KEY and restart",
		detail.String(),
	)
	return errKeyRejected
}

// throttled logs and records a throttle by Garmin and returns errThrottled.
func (run *syncRun) throttled(ctx context.Context, phaseName, item string, err error) error {
	requests := run.garmin.RequestCount()
	run.log.Warn(
		"garmin sync: throttled by Garmin; retrying later",
		"phase",
		phaseName,
		"item",
		item,
		"requests",
		requests,
		"retry_in",
		throttleWait,
	)
	detail := itemDetail{Phase: phaseName, Item: item, RequestsSoFar: requests}
	if _, err := errorlog.Add(ctx, run.database.SQL(), run.syncError(codeThrottled, err.Error(), detail.String())); err != nil {
		return err
	}
	return errThrottled
}

// recordFailure counts a failed attempt at item, logs and records it. It
// returns errRetryLater until the item has failed db.MaxAttempts times,
// then nil.
func (run *syncRun) recordFailure(ctx context.Context, phaseName, item string, err error) error {
	attempts, storeErr := run.database.RecordFailure(ctx, item, err.Error())
	if storeErr != nil {
		return storeErr
	}
	run.log.Warn("garmin sync: item failed", "phase", phaseName, "item", item, "attempt", attempts, "err", err)
	detail := itemDetail{Phase: phaseName, Item: item, Attempt: attempts, RequestsSoFar: run.garmin.RequestCount()}
	id, storeErr := errorlog.Add(ctx, run.database.SQL(), run.syncError(codeFailed, err.Error(), detail.String()))
	if storeErr != nil {
		return storeErr
	}
	if attempts >= db.MaxAttempts {
		return nil
	}
	if run.stopErrorID == 0 {
		run.stopErrorID = id
	}
	return errRetryLater
}

// syncError returns an error of the run, stamped now.
func (run *syncRun) syncError(code, message, detail string) errorlog.Error {
	return errorlog.Error{
		At:      run.now(),
		Type:    errorTypeSync,
		Code:    code,
		Message: message,
		Detail:  detail,
		LinkID:  run.syncID,
	}
}

// recordError stores an error of the run and returns its id, or 0 if it could
// not be stored.
func (run *syncRun) recordError(ctx context.Context, code, message, detail string) int64 {
	return run.worker.recordError(ctx, run.syncError(code, message, detail))
}

// itemDetail is the detail of a sync error about one item, stored as JSON.
type itemDetail struct {
	Phase         string `json:"phase"`
	Item          string `json:"item"`
	Attempt       int    `json:"attempt"`
	RequestsSoFar int    `json:"requests_so_far"`
}

// String returns detail as JSON.
func (detail itemDetail) String() string {
	// The error is ignored: a struct of strings and ints always encodes.
	encoded, _ := json.Marshal(detail)
	return string(encoded)
}
