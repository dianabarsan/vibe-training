package garminsync

import (
	"context"
	"database/sql"
	"fmt"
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

// SyncStatusBody is syncStatusBody.
var SyncStatusBody = syncStatusBody

// PretendSyncing marks a sync as running, as runSync does, and returns
// whether its stop was called.
func (worker *Worker) PretendSyncing(t *testing.T) (stopped func() bool) {
	ctx, cancel := context.WithCancel(t.Context())
	worker.mutex.Lock()
	worker.stopSync = cancel
	worker.mutex.Unlock()
	return func() bool { return ctx.Err() != nil }
}

// GetSyncs returns up to limit syncs, newest first, so tests can check the
// rows a sync wrote. The app never lists syncs. limit must be positive.
func GetSyncs(ctx context.Context, database *db.DB, limit int) ([]Sync, error) {
	if err := db.CheckLimit(limit); err != nil {
		return nil, fmt.Errorf("syncs: %w", err)
	}
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT id, started_at, ended_at, trigger, from_day, to_day, activities, health_days, splits, outcome, error_id
		FROM syncs ORDER BY started_at DESC, id DESC LIMIT ?`,
		limit,
	)
	found, err := db.ScanAll(rows, err, scanSync)
	if err != nil {
		return nil, fmt.Errorf("syncs: %w", err)
	}
	return found, nil
}

func scanSync(rows *sql.Rows) (Sync, error) {
	var run Sync
	var startedAt string
	var endedAt sql.NullString
	var errorID sql.NullInt64
	if err := rows.Scan(
		&run.ID,
		&startedAt,
		&endedAt,
		&run.Trigger,
		&run.FromDay,
		&run.ToDay,
		&run.Activities,
		&run.HealthDays,
		&run.Splits,
		&run.Outcome,
		&errorID,
	); err != nil {
		return Sync{}, err
	}
	run.ErrorID = errorID.Int64
	var err error
	if run.StartedAt, err = db.ParseTime(startedAt); err != nil {
		return Sync{}, fmt.Errorf("sync start: %w", err)
	}
	if run.EndedAt, err = db.ParseTime(endedAt.String); err != nil {
		return Sync{}, fmt.Errorf("sync end: %w", err)
	}
	return run, nil
}
