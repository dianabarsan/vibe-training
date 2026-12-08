// Package garminsync keeps the store's copy of Garmin data up to date: a
// background worker backfills history, then syncs a short recent window on
// request, saving progress after every chunk so a restart resumes.
package garminsync

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

const (
	// throttleWait is how long the worker waits after Garmin throttles it.
	throttleWait = 5 * time.Minute
	// splitMeters is the length of a run's computed splits.
	splitMeters = 1000
)

// Worker states, as reported by Status.
const (
	StateNotConnected = "not_connected" // no Garmin key configured
	StateKeyRejected  = "key_rejected"  // Garmin rejected the key; stopped until restart
	StateSyncing      = "syncing"
	StateThrottled    = "throttled" // waiting until Status.RetryAt
	StateUpToDate     = "up_to_date"
	StateIdle         = "idle" // not started yet, or the last sync left work for the next
)

// Sync triggers, as recorded in the syncs table.
const (
	TriggerServerStart = "server_start"
	TriggerAppOpen     = "app_open"
	TriggerTimer       = "timer"
	TriggerRefresh     = "refresh"
	TriggerFetchYear   = "fetch_year"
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

// Sync phases, as recorded in sync error details.
const (
	phaseActivities = "activities"
	phaseHealth     = "health"
	phaseSplits     = "splits"
)

var (
	// errThrottled ends a pass when Garmin throttles; the sync resumes later.
	errThrottled = errors.New("throttled by Garmin")
	// errKeyRejected ends the sync and stops the worker.
	errKeyRejected = errors.New("garmin rejected the API key")
	// errRetryLater stops a phase at an item that failed, leaving it and
	// everything after it to the next sync.
	errRetryLater = errors.New("item failed; retry on the next sync")
)

// Status is the worker's state for the Data page.
type Status struct {
	// State is one of the State constants.
	State string
	// RetryAt is when a throttled worker tries again; zero otherwise.
	RetryAt time.Time
	// LastSyncAt is when the last complete sync ended; zero if never.
	LastSyncAt time.Time
	// SkippedItems counts items that failed store.MaxAttempts times.
	SkippedItems int
	// Unavailable lists the health kinds Garmin refuses to provide.
	Unavailable []string
}

// Worker fetches Garmin data into the store, one sync at a time.
type Worker struct {
	store    *store.Store
	garmin   Garmin
	counter  *RequestCounter
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	// trigger holds the trigger of the sync asked for, if any.
	trigger chan string

	mu          sync.Mutex
	state       string
	retryAt     time.Time
	lastSyncAt  time.Time
	skipped     int
	unavailable []string
	// extend is set by FetchAnotherYear and cleared once a sync has saved the
	// extension, so a second press in between is ignored.
	extend bool
	// retryRefused makes the next sync ask again for the kinds in unavailable.
	retryRefused bool
	// stopSync ends the running sync; nil when none runs.
	stopSync context.CancelFunc
}

// New returns a worker that syncs garmin into db, with "today" and the sync
// window in location. A nil garmin means no Garmin key is configured: the
// worker does nothing.
func New(db *store.Store, garmin Garmin, counter *RequestCounter, location *time.Location, log *slog.Logger, now func() time.Time) *Worker {
	state := StateIdle
	if garmin == nil {
		state = StateNotConnected
	}
	return &Worker{
		store: db, garmin: garmin, counter: counter, location: location, log: log, now: now,
		trigger: make(chan string, 1),
		state:   state,
	}
}

// Run closes the syncs a crash left open, syncs straight away (which starts
// or resumes the backfill), then once per accepted Sync, until ctx ends. It
// returns when ctx ends.
func (worker *Worker) Run(ctx context.Context) {
	if worker.garmin == nil {
		<-ctx.Done()
		return
	}
	worker.closeCrashedSyncs(ctx)
	worker.loadRefused(ctx)
	trigger := TriggerServerStart
	for worker.sync(ctx, trigger) {
		select {
		case <-ctx.Done():
			return
		case trigger = <-worker.trigger:
		}
	}
	<-ctx.Done()
}

// closeCrashedSyncs marks the syncs still open from before the restart as
// failed: the server stopped without closing them.
func (worker *Worker) closeCrashedSyncs(ctx context.Context) {
	open, err := worker.store.OpenSyncs(ctx)
	if err != nil {
		worker.log.Error("garmin sync: read open syncs", "err", err)
		return
	}
	for _, id := range open {
		errorID := worker.recordError(ctx, store.Error{
			At: worker.now(), Type: errorTypeSync, Code: codeInterrupted, Message: "server crashed during sync", LinkID: id,
		})
		worker.closeSync(ctx, id, store.SyncEnd{Outcome: outcomeFailed, ErrorID: errorID})
	}
}

// loadRefused shows the kinds Garmin refused before the restart as
// unavailable, while the first sync asks for each of them once more.
func (worker *Worker) loadRefused(ctx context.Context) {
	missing, err := worker.store.RefusedKinds(ctx)
	if err != nil {
		worker.log.Error("garmin sync: read refused kinds", "err", err)
		return
	}
	worker.mu.Lock()
	defer worker.mu.Unlock()
	for _, kind := range healthKinds {
		if _, ok := missing[kind]; ok {
			worker.unavailable = append(worker.unavailable, kind)
		}
	}
	worker.retryRefused = true
}

// Sync asks for a sync, recorded with trigger (one of the Trigger
// constants). It does nothing while a sync runs or is already asked for, while
// throttled, not connected or rejected: nothing is queued.
func (worker *Worker) Sync(trigger string) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.askLocked(trigger)
}

// askLocked asks for a sync with trigger if the state allows one and none is
// asked for yet, and reports whether it did. worker.mu must be held.
func (worker *Worker) askLocked(trigger string) bool {
	if !worker.canSyncLocked() {
		return false
	}
	select {
	case worker.trigger <- trigger:
		return true
	default: // one is already asked for
		return false
	}
}

// canSyncLocked reports whether the state allows a new sync request. worker.mu
// must be held.
func (worker *Worker) canSyncLocked() bool {
	switch worker.state {
	case StateNotConnected, StateKeyRejected, StateThrottled, StateSyncing:
		return false
	}
	return true
}

// Stop ends the running sync, if any; its progress so far is kept. It is
// safe to call from any goroutine.
func (worker *Worker) Stop() {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if worker.stopSync != nil {
		worker.stopSync()
	}
}

// FetchAnotherYear extends the history 12 months further back and asks for a
// sync that fetches it. It does nothing while an earlier extension, or the
// first backfill, is unfinished, so repeated presses add only one year.
func (worker *Worker) FetchAnotherYear() {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if worker.extend || !worker.canSyncLocked() {
		return
	}
	// Read under worker.mu: a sync clears worker.extend under it only after saving the
	// extension, so this read sees either the flag or the saved extension.
	progress, err := worker.store.GetProgress(context.Background())
	if err != nil {
		worker.log.Error("garmin sync: read progress", "err", err)
		return
	}
	if progress.LastSyncAt.IsZero() || progress.ActivitiesResumeAt != "" || progress.HealthResumeAt != "" {
		return
	}
	if worker.askLocked(TriggerFetchYear) {
		worker.extend = true
	}
}

// Status returns the worker's current state.
func (worker *Worker) Status() Status {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	return Status{
		State:        worker.state,
		RetryAt:      worker.retryAt,
		LastSyncAt:   worker.lastSyncAt,
		SkippedItems: worker.skipped,
		Unavailable:  slices.Clone(worker.unavailable),
	}
}

// sync runs one sync, recorded with trigger, to its end, waiting out
// throttles. It reports whether the worker should keep going: false once ctx
// ends or the key is rejected.
func (worker *Worker) sync(ctx context.Context, trigger string) bool {
	syncCtx, request := worker.beginSync(ctx)
	defer worker.endSync()
	run := newSyncRun(worker)
	id, err := worker.store.StartSync(ctx, trigger, run.now())
	if err != nil {
		worker.log.Error("garmin sync: record sync start", "err", err)
		worker.setState(StateIdle, time.Time{})
		return ctx.Err() == nil
	}
	run.syncID = id
	worker.counter.Reset()
	if !request.retryRefused {
		for _, kind := range request.refused {
			run.refused[kind] = true
		}
	}
	err = worker.startRun(syncCtx, run, request)
	for err == nil {
		err = run.pass(syncCtx)
		if !errors.Is(err, errThrottled) {
			break
		}
		err = worker.waitOutThrottle(syncCtx)
	}
	return worker.finish(ctx, syncCtx, run, err)
}

// syncRequest is what a sync was asked to do when it started.
type syncRequest struct {
	extend, retryRefused bool
	// refused holds the kinds Garmin refused before this sync.
	refused []string
}

// beginSync takes the pending request, marks the worker as syncing and
// returns the context that Stop ends.
func (worker *Worker) beginSync(ctx context.Context) (context.Context, syncRequest) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	select {
	case <-worker.trigger: // this sync answers any request made before it started
	default:
	}
	request := syncRequest{
		extend: worker.extend, retryRefused: worker.retryRefused, refused: slices.Clone(worker.unavailable),
	}
	worker.retryRefused = false
	worker.state = StateSyncing
	syncCtx, cancel := context.WithCancel(ctx)
	worker.stopSync = cancel
	return syncCtx, request
}

// endSync releases the running sync's context.
func (worker *Worker) endSync() {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.stopSync()
	worker.stopSync = nil
}

// startRun starts run. A failed start keeps the request for the next sync; a
// saved extension clears the request for it.
func (worker *Worker) startRun(ctx context.Context, run *syncRun, request syncRequest) error {
	err := run.start(ctx, request.extend)
	worker.mu.Lock()
	defer worker.mu.Unlock()
	switch {
	case err != nil:
		worker.retryRefused = worker.retryRefused || request.retryRefused // the extension stays in worker.extend
	case request.extend:
		worker.extend = false // saved by start
	}
	return err
}

// waitOutThrottle waits throttleWait, or until ctx ends.
func (worker *Worker) waitOutThrottle(ctx context.Context) error {
	worker.setState(StateThrottled, worker.now().Add(throttleWait))
	timer := time.NewTimer(throttleWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		worker.setState(StateSyncing, time.Time{})
		return nil
	}
}

// finish records how the sync ended and reports whether to keep going.
func (worker *Worker) finish(ctx, syncCtx context.Context, run *syncRun, err error) bool {
	if ctx.Err() != nil {
		// Shutting down: progress is saved, the row is closed regardless.
		ctx = context.WithoutCancel(ctx)
		errorID := run.recordError(ctx, codeInterrupted, "server stopped during sync", "")
		worker.closeSync(ctx, run.syncID, run.end(outcomeFailed, errorID))
		return false
	}
	state, end := worker.outcome(ctx, syncCtx, run, err)
	worker.closeSync(ctx, run.syncID, end)
	worker.updateSkipped(ctx)
	worker.setState(state, time.Time{})
	return state != StateKeyRejected
}

// outcome returns the state and the syncs row that the run's end err leads to.
func (worker *Worker) outcome(ctx, syncCtx context.Context, run *syncRun, err error) (string, store.SyncEnd) {
	switch {
	case err == nil:
		return worker.ranToEnd(ctx, run)
	case syncCtx.Err() != nil:
		return StateIdle, run.end(outcomeStopped, 0)
	case errors.Is(err, errKeyRejected):
		return StateKeyRejected, run.end(outcomeFailed, run.stopErrorID)
	}
	worker.log.Error("garmin sync: stopped", "err", err)
	return StateIdle, run.end(outcomeFailed, run.recordError(ctx, codeStore, "sync stopped: "+err.Error(), ""))
}

// ranToEnd saves a sync that went through every phase as synced when it
// reached today, and returns the state and syncs row: done when nothing was
// left for the next sync.
func (worker *Worker) ranToEnd(ctx context.Context, run *syncRun) (string, store.SyncEnd) {
	if !run.complete() {
		return StateIdle, run.end(outcomeFailed, run.stopErrorID)
	}
	if err := run.markSynced(ctx); err != nil {
		worker.log.Error("garmin sync: save sync time", "err", err)
		return StateIdle, run.end(outcomeFailed, run.recordError(ctx, codeStore, "save sync time: "+err.Error(), ""))
	}
	if run.stopErrorID != 0 {
		return StateUpToDate, run.end(outcomeFailed, run.stopErrorID)
	}
	return StateUpToDate, run.end(outcomeDone, 0)
}

// closeSync closes the syncs row id with end, stamped now.
func (worker *Worker) closeSync(ctx context.Context, id int64, end store.SyncEnd) {
	end.EndedAt = worker.now()
	if err := worker.store.FinishSync(ctx, id, end); err != nil {
		worker.log.Error("garmin sync: record sync end", "sync", id, "err", err)
	}
}

// recordError stores syncError and returns its id, or 0 if it could not be
// stored.
func (worker *Worker) recordError(ctx context.Context, syncError store.Error) int64 {
	id, err := worker.store.RecordError(ctx, syncError)
	if err != nil {
		worker.log.Error("garmin sync: record error", "code", syncError.Code, "err", err)
		return 0
	}
	return id
}

func (worker *Worker) setState(state string, retryAt time.Time) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.state, worker.retryAt = state, retryAt
}

func (worker *Worker) setLastSyncAt(lastSyncAt time.Time) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.lastSyncAt = lastSyncAt
}

// updateSkipped refreshes the skipped item count shown by Status.
func (worker *Worker) updateSkipped(ctx context.Context) {
	skipped, err := worker.store.SkippedItems(ctx)
	if err != nil {
		worker.log.Error("garmin sync: count skipped items", "err", err)
		return
	}
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.skipped = skipped
}

// markUnavailable records that Garmin refuses to provide kind.
func (worker *Worker) markUnavailable(kind string) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if !slices.Contains(worker.unavailable, kind) {
		worker.unavailable = append(worker.unavailable, kind)
	}
}

// markAvailable removes kind from the kinds Garmin refuses.
func (worker *Worker) markAvailable(kind string) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.unavailable = slices.DeleteFunc(worker.unavailable, func(unavailable string) bool { return unavailable == kind })
}
