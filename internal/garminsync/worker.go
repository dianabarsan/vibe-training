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

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/health"
)

const (
	// throttleWait is how long the worker waits after Garmin throttles it.
	throttleWait = 5 * time.Minute
	// splitMeters is the length of a run's computed splits.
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
	TriggerNewChat     = "new_chat" // the page opened a new chat
)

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
	// LastSyncID is the id of the most recent syncs row, 0 when there is none.
	LastSyncID int64
	// LastSyncDone is true when that sync ended with outcome done; false while
	// it runs or when it did not complete.
	LastSyncDone bool
	// SkippedItems counts items that failed db.MaxAttempts times.
	SkippedItems int
	// Unavailable lists the health types Garmin refuses to provide.
	Unavailable []string
}

// Worker fetches Garmin data into the store, one sync at a time.
type Worker struct {
	database *db.DB
	garmin   garminconnector.Garmin
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	// trigger holds the trigger of the sync asked for, if any.
	trigger chan string

	mutex       sync.Mutex
	state       string
	retryAt     time.Time
	lastSyncAt  time.Time
	skipped     int
	unavailable []string
	// extend is set by FetchAnotherYear and cleared once a sync has saved the
	// extension, so a second press in between is ignored.
	extend bool
	// retryRefused makes the next sync ask again for the types in unavailable.
	retryRefused bool
	// stopSync ends the running sync; nil when none runs.
	stopSync context.CancelFunc
}

// New returns a worker that syncs garmin into database, with "today" and the sync
// window in location. A nil garmin means no Garmin key is configured: the
// worker does nothing.
func New(database *db.DB, garmin garminconnector.Garmin, location *time.Location, log *slog.Logger, now func() time.Time) *Worker {
	state := StateIdle
	if garmin == nil {
		state = StateNotConnected
	}
	return &Worker{
		database: database,
		garmin:   garmin,
		location: location,
		log:      log,
		now:      now,
		trigger:  make(chan string, 1),
		state:    state,
	}
}

// Run closes the syncs a crash left open, syncs straight away (which starts
// or resumes the backfill), then once per accepted Sync, until ctx ends. It
// returns when ctx ends.
func (worker *Worker) Run(ctx context.Context) {
	worker.closeCrashedSyncs(ctx)
	if worker.garmin == nil {
		<-ctx.Done()
		return
	}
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

// loadRefused shows the types Garmin refused before the restart as
// unavailable, while the first sync asks for each of them once more.
func (worker *Worker) loadRefused(ctx context.Context) {
	missing, err := GetRefusedHealthTypes(ctx, worker.database)
	if err != nil {
		worker.logUnlessStopped(ctx, "garmin sync: read refused health types", err)
		return
	}
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	for _, healthType := range health.Types {
		if _, ok := missing[healthType]; ok {
			worker.unavailable = append(worker.unavailable, healthType)
		}
	}
	worker.retryRefused = true
}

// Sync asks for a sync, recorded with trigger (one of the Trigger
// constants). It does nothing while a sync runs or is already asked for, while
// throttled, not connected or rejected: nothing is queued.
func (worker *Worker) Sync(trigger string) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.askLocked(trigger)
}

// askLocked asks for a sync with trigger if the state allows one and none is
// asked for yet, and reports whether it did. worker.mutex must be held.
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

// canSyncLocked reports whether the state allows a new sync request. worker.mutex
// must be held.
func (worker *Worker) canSyncLocked() bool {
	switch worker.state {
	case StateNotConnected, StateKeyRejected, StateSyncing:
		return false
	case StateThrottled:
		// A running sync waiting out its throttle is not asked again. A throttle
		// kept after a Stop ends at its retry time.
		return worker.stopSync == nil && !worker.now().Before(worker.retryAt)
	}
	return true
}

// Stop ends the running sync, if any; its progress so far is kept. It is
// safe to call from any goroutine.
func (worker *Worker) Stop() {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if worker.stopSync != nil {
		worker.stopSync()
	}
}

// FetchAnotherYear extends the history 12 months further back and asks for a
// sync that fetches it. It does nothing while an earlier extension, or the
// first backfill, is unfinished, so repeated presses add only one year.
func (worker *Worker) FetchAnotherYear() {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if worker.extend || !worker.canSyncLocked() {
		return
	}
	// Read under worker.mutex: a sync clears worker.extend under it only after saving the
	// extension, so this read sees either the flag or the saved extension.
	progress, err := GetProgress(context.Background(), worker.database)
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
func (worker *Worker) Status(ctx context.Context) Status {
	lastSync, err := GetLastSync(ctx, worker.database)
	if err != nil {
		worker.log.Error("garmin sync: read last sync", "err", err)
	}
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	return Status{
		State:        worker.state,
		RetryAt:      worker.retryAt,
		LastSyncAt:   worker.lastSyncAt,
		LastSyncID:   lastSync.ID,
		LastSyncDone: lastSync.Outcome == outcomeDone,
		SkippedItems: worker.skipped,
		Unavailable:  slices.Clone(worker.unavailable),
	}
}

// sync runs one sync, recorded with trigger, to its end, waiting out
// throttles. It reports whether the worker should keep going: false once ctx
// ends or the key is rejected.
func (worker *Worker) sync(ctx context.Context, trigger string) bool {
	syncCtx, request, previous := worker.beginSync(ctx)
	defer worker.endSync()
	run := newSyncRun(worker)
	if !worker.recordStart(ctx, run, trigger, request) {
		worker.setState(previous, time.Time{})
		return ctx.Err() == nil
	}
	worker.garmin.ResetRequestCount()
	if !request.retryRefused {
		for _, healthType := range request.refused {
			run.refused[healthType] = true
		}
	}
	err := worker.startRun(syncCtx, run, request)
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
	// refused holds the types Garmin refused before this sync.
	refused []string
}

// beginSync takes the pending request, marks the worker as syncing and
// returns the context that Stop ends and the state from before.
func (worker *Worker) beginSync(ctx context.Context) (context.Context, syncRequest, string) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	select {
	case <-worker.trigger: // this sync answers any request made before it started
	default:
	}
	request := syncRequest{
		extend:       worker.extend,
		retryRefused: worker.retryRefused,
		refused:      slices.Clone(worker.unavailable),
	}
	worker.retryRefused = false
	previous := worker.state
	worker.state = StateSyncing
	syncCtx, cancel := context.WithCancel(ctx)
	worker.stopSync = cancel
	return syncCtx, request, previous
}

// endSync releases the running sync's context.
func (worker *Worker) endSync() {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.stopSync()
	worker.stopSync = nil
}

// startRun starts run. A failed start keeps the request for the next sync; a
// saved extension clears the request for it.
func (worker *Worker) startRun(ctx context.Context, run *syncRun, request syncRequest) error {
	err := run.start(ctx, request.extend)
	if err != nil {
		worker.keepRequest(request)
		return err
	}
	if request.extend {
		worker.mutex.Lock()
		worker.extend = false // saved by start
		worker.mutex.Unlock()
	}
	return nil
}

// keepRequest keeps what a sync that didn't run was asked to do for the next
// one. The extension is still in worker.extend: only a saved one clears it.
func (worker *Worker) keepRequest(request syncRequest) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.retryRefused = worker.retryRefused || request.retryRefused
}

// logUnlessStopped logs err as an error, unless ctx has ended: then the
// server is stopping and the failure is expected.
func (worker *Worker) logUnlessStopped(ctx context.Context, message string, err error) {
	if ctx.Err() != nil {
		return
	}
	worker.log.Error(message, "err", err)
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
	stopped := ctx.Err() != nil
	// Shutting down: progress is saved, the row is closed regardless.
	ctx = context.WithoutCancel(ctx)
	if stopped && err != nil {
		errorID := run.recordError(ctx, codeInterrupted, "server stopped during sync", "")
		worker.closeSync(ctx, run.syncID, run.end(outcomeFailed, errorID))
		return false
	}
	retryAt := worker.throttleEnd()
	state, end := worker.outcome(ctx, syncCtx, run, err)
	worker.closeSync(ctx, run.syncID, end)
	worker.updateSkipped(ctx)
	if state == StateIdle && end.Outcome == outcomeStopped && !retryAt.IsZero() {
		// Stopped while waiting out a throttle: Garmin's wait still holds.
		state = StateThrottled
	} else {
		retryAt = time.Time{}
	}
	worker.setState(state, retryAt)
	return !stopped && state != StateKeyRejected
}

// outcome returns the state and the syncs row that the run's end err leads to.
func (worker *Worker) outcome(ctx, syncCtx context.Context, run *syncRun, err error) (string, SyncEnd) {
	switch {
	case err == nil:
		return worker.ranToEnd(ctx, run)
	case errors.Is(err, errKeyRejected):
		// Before the stop case: a Stop landing after the rejection must not hide it.
		return StateKeyRejected, run.end(outcomeFailed, run.stopErrorID)
	case syncCtx.Err() != nil:
		return StateIdle, run.end(outcomeStopped, 0)
	}
	worker.log.Error("garmin sync: stopped", "err", err)
	return StateIdle, run.end(outcomeFailed, run.recordError(ctx, codeStore, "sync stopped: "+err.Error(), ""))
}

// ranToEnd saves a sync that went through every phase as synced when it
// reached today, and returns the state and syncs row: done when nothing was
// left for the next sync.
func (worker *Worker) ranToEnd(ctx context.Context, run *syncRun) (string, SyncEnd) {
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

// throttleEnd returns the retry time while the worker is throttled, else zero.
func (worker *Worker) throttleEnd() time.Time {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if worker.state != StateThrottled {
		return time.Time{}
	}
	return worker.retryAt
}

func (worker *Worker) setState(state string, retryAt time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.state, worker.retryAt = state, retryAt
}

func (worker *Worker) setLastSyncAt(lastSyncAt time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.lastSyncAt = lastSyncAt
}

// updateSkipped refreshes the skipped item count shown by Status.
func (worker *Worker) updateSkipped(ctx context.Context) {
	skipped, err := GetSkippedItemCount(ctx, worker.database)
	if err != nil {
		worker.log.Error("garmin sync: count skipped items", "err", err)
		return
	}
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.skipped = skipped
}

// markUnavailable records that Garmin refuses to provide healthType.
func (worker *Worker) markUnavailable(healthType string) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if !slices.Contains(worker.unavailable, healthType) {
		worker.unavailable = append(worker.unavailable, healthType)
	}
}

// markAvailable removes healthType from the types Garmin refuses.
func (worker *Worker) markAvailable(healthType string) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.unavailable = slices.DeleteFunc(worker.unavailable, func(unavailable string) bool { return unavailable == healthType })
}
