package garminsync

import "context"

// NewGarminAt is NewGarmin against a local test server.
var NewGarminAt = newGarmin

// CountRequest counts one request, for fakes that send none.
func CountRequest(counter *RequestCounter) { counter.count.Add(1) }

// SyncCancelledAtEnd runs one sync as Run's first, and cancels ctx once the
// phases have returned, before the sync is closed: a shutdown right after the
// last phase.
func (worker *Worker) SyncCancelledAtEnd(ctx context.Context, cancel context.CancelFunc) {
	syncCtx, request, _ := worker.beginSync(ctx)
	defer worker.endSync()
	run := newSyncRun(worker)
	worker.recordStart(ctx, run, TriggerServerStart, request)
	worker.counter.Reset()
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
	worker.counter.Reset()
	err := worker.startRun(syncCtx, run, request)
	if err == nil {
		err = run.pass(syncCtx)
	}
	worker.Stop()
	worker.finish(ctx, syncCtx, run, err)
}
