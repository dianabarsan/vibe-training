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
	// staleAfter is how old the last sync must be for TriggerIfStale to sync.
	staleAfter = 15 * time.Minute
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

// Sync phases, as recorded in the sync log.
const (
	phaseActivities = "activities"
	phaseHealth     = "health"
	phaseSplits     = "splits"
)

// Sync log event kinds.
const (
	eventThrottled = "throttled"
	eventFailed    = "failed"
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
	// trigger holds at most one pending sync request.
	trigger chan struct{}

	mu          sync.Mutex
	state       string
	retryAt     time.Time
	lastSyncAt  time.Time
	lastRunEnd  time.Time // when the last sync ended, complete or not
	skipped     int
	unavailable []string
	// extend is set by FetchAnotherYear and cleared once a sync has saved the
	// extension, so a second press in between is ignored.
	extend bool
	// retryRefused makes the next sync ask again for the kinds in unavailable.
	retryRefused bool
	// retryingStart marks the sync queued because the last one failed to
	// start; if it fails to start too, it waits for the next trigger.
	retryingStart bool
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
		trigger: make(chan struct{}, 1),
		state:   state,
	}
}

// Run syncs straight away (which starts or resumes the backfill), then once
// per Trigger, until ctx ends. It returns when ctx ends.
func (worker *Worker) Run(ctx context.Context) {
	if worker.garmin == nil {
		<-ctx.Done()
		return
	}
	worker.loadRefused(ctx)
	for worker.sync(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-worker.trigger:
		}
	}
	<-ctx.Done()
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

// Trigger asks for a sync. During a sync it queues one more (further requests
// are dropped); while throttled, not connected or rejected it does nothing.
func (worker *Worker) Trigger() {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.triggerLocked()
}

// triggerLocked queues a sync if the state allows one, and reports whether it
// did. worker.mu must be held.
func (worker *Worker) triggerLocked() bool {
	if !worker.canSyncLocked() {
		return false
	}
	select {
	case worker.trigger <- struct{}{}:
	default: // one is already pending
	}
	return true
}

// canSyncLocked reports whether the state allows a new sync request. worker.mu
// must be held.
func (worker *Worker) canSyncLocked() bool {
	switch worker.state {
	case StateNotConnected, StateKeyRejected, StateThrottled:
		return false
	}
	return true
}

// TriggerIfStale asks for a sync when none is running and the last one ended
// at least staleAfter ago.
func (worker *Worker) TriggerIfStale() {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if worker.state != StateIdle && worker.state != StateUpToDate {
		return
	}
	if worker.now().Sub(worker.lastRunEnd) < staleAfter {
		return
	}
	worker.triggerLocked()
}

// Refresh gives skipped items another attempt and asks for a sync. Like
// Trigger, it does nothing while throttled, not connected or rejected.
func (worker *Worker) Refresh() {
	worker.mu.Lock()
	canSync := worker.canSyncLocked()
	worker.mu.Unlock()
	if !canSync {
		return
	}
	// Reset before triggering, so the sync sees the reset.
	ctx := context.Background()
	if err := worker.store.ResetSkipped(ctx); err != nil {
		worker.log.Error("garmin sync: reset skipped items", "err", err)
		return
	}
	worker.updateSkipped(ctx)
	worker.mu.Lock()
	worker.retryRefused = true
	worker.mu.Unlock()
	worker.Trigger()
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
	if worker.triggerLocked() {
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

// sync runs one sync to its end, waiting out throttles. It reports whether
// the worker should keep going: false once ctx ends or the key is rejected.
func (worker *Worker) sync(ctx context.Context) bool {
	request := worker.beginSync()
	worker.counter.Reset()
	run := newSyncRun(worker)
	if !request.retryRefused {
		for _, kind := range request.refused {
			run.refused[kind] = true
		}
	}
	err := worker.startRun(ctx, run, request)
	for err == nil {
		err = run.pass(ctx)
		if !errors.Is(err, errThrottled) {
			break
		}
		err = worker.waitOutThrottle(ctx)
	}
	return worker.finish(ctx, run, err)
}

// syncRequest is what a sync was asked to do when it started.
type syncRequest struct {
	extend, retryRefused, retrying bool
	// refused holds the kinds Garmin refused before this sync.
	refused []string
}

// beginSync takes the pending request and marks the worker as syncing.
func (worker *Worker) beginSync() syncRequest {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	select {
	case <-worker.trigger: // this sync answers any request made before it started
	default:
	}
	request := syncRequest{
		extend: worker.extend, retryRefused: worker.retryRefused, retrying: worker.retryingStart,
		refused: slices.Clone(worker.unavailable),
	}
	worker.retryRefused, worker.retryingStart = false, false
	worker.state = StateSyncing
	return request
}

// startRun starts run. A failed start is retried; a saved extension clears
// the request for it.
func (worker *Worker) startRun(ctx context.Context, run *syncRun, request syncRequest) error {
	err := run.start(ctx, request.extend)
	switch {
	case err != nil:
		worker.retryStart(request.retryRefused, request.retrying)
	case request.extend:
		worker.mu.Lock()
		worker.extend = false // saved by start
		worker.mu.Unlock()
	}
	return err
}

// retryStart keeps what a sync that failed to start was asked to do (the
// extension stays in worker.extend) and queues one more sync for it, unless that
// sync was itself the retry: a store that keeps failing waits for a trigger.
func (worker *Worker) retryStart(retryRefused, retrying bool) {
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.retryRefused = worker.retryRefused || retryRefused
	if !retrying && worker.triggerLocked() {
		worker.retryingStart = true
	}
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
func (worker *Worker) finish(ctx context.Context, run *syncRun, err error) bool {
	if ctx.Err() != nil {
		return false // shutting down; progress is saved
	}
	state, keepGoing := StateIdle, true
	switch {
	case errors.Is(err, errKeyRejected):
		state, keepGoing = StateKeyRejected, false
	case err != nil:
		worker.log.Error("garmin sync: stopped", "err", err)
	case run.complete():
		if err := run.markSynced(ctx); err != nil {
			worker.log.Error("garmin sync: save sync time", "err", err)
		} else {
			state = StateUpToDate
		}
	}
	worker.updateSkipped(ctx)
	worker.mu.Lock()
	defer worker.mu.Unlock()
	worker.state, worker.retryAt = state, time.Time{}
	worker.lastRunEnd = worker.now()
	return keepGoing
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
