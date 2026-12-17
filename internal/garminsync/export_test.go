package garminsync

import (
	"context"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// SyncCancelledAtEnd runs one sync as Run's first, and cancels ctx once the
// phases have returned, before the sync is closed: a shutdown right after the
// last phase.
func (worker *Worker) SyncCancelledAtEnd(ctx context.Context, cancel context.CancelFunc) {
	syncCtx, request, _ := worker.beginSync(ctx)
	defer worker.endSync()
	run := newSyncRun(worker)
	worker.recordStart(ctx, run, TriggerServerStart, request)
	worker.garmin.ResetRequestCount()
	err := worker.startRun(syncCtx, run, request)
	if err == nil {
		err = run.pass(syncCtx)
	}
	cancel()
	worker.finish(ctx, syncCtx, run, err)
}

// SyncStoppedAtEnd runs one sync as Run's first, and calls Stop once the
// phases have returned, before the sync is closed: a Stop that lands after
// the phases ended.
func (worker *Worker) SyncStoppedAtEnd(ctx context.Context) {
	syncCtx, request, _ := worker.beginSync(ctx)
	defer worker.endSync()
	run := newSyncRun(worker)
	worker.recordStart(ctx, run, TriggerServerStart, request)
	worker.garmin.ResetRequestCount()
	err := worker.startRun(syncCtx, run, request)
	if err == nil {
		err = run.pass(syncCtx)
	}
	worker.Stop()
	worker.finish(ctx, syncCtx, run, err)
}

// NewTestFeature returns a feature over worker and database whose worker is
// not running, so a sync asked for stays pending.
func NewTestFeature(worker *Worker, database *db.DB) *Feature {
	return &Feature{worker: worker, database: database, stopWorker: func() {}}
}

// PendingTrigger returns the trigger of the sync asked for, or "" when none is.
func (worker *Worker) PendingTrigger() string {
	select {
	case trigger := <-worker.trigger:
		return trigger
	default:
		return ""
	}
}

// StatusBody is statusBody.
var StatusBody = statusBody

// DataSummary is dataSummary.
type DataSummary = dataSummary

// BuildTools is buildTools.
var BuildTools = buildTools

// PretendSyncing marks a sync as running, as runSync does, and returns
// whether its stop was called.
func (worker *Worker) PretendSyncing(t *testing.T) (stopped func() bool) {
	ctx, cancel := context.WithCancel(t.Context())
	worker.mutex.Lock()
	worker.stopSync = cancel
	worker.mutex.Unlock()
	return func() bool { return ctx.Err() != nil }
}
