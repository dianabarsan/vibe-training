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
	st      *store.Store
	g       Garmin
	counter *RequestCounter
	loc     *time.Location
	log     *slog.Logger
	now     func() time.Time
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

// New returns a worker that syncs g into st, with "today" and the sync window
// in loc. A nil g means no Garmin key is configured: the worker does nothing.
func New(st *store.Store, g Garmin, counter *RequestCounter, loc *time.Location, log *slog.Logger, now func() time.Time) *Worker {
	state := StateIdle
	if g == nil {
		state = StateNotConnected
	}
	return &Worker{
		st: st, g: g, counter: counter, loc: loc, log: log, now: now,
		trigger: make(chan struct{}, 1),
		state:   state,
	}
}

// Run syncs straight away (which starts or resumes the backfill), then once
// per Trigger, until ctx ends. It returns when ctx ends.
func (w *Worker) Run(ctx context.Context) {
	if w.g == nil {
		<-ctx.Done()
		return
	}
	w.loadRefused(ctx)
	for w.sync(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-w.trigger:
		}
	}
	<-ctx.Done()
}

// loadRefused shows the kinds Garmin refused before the restart as
// unavailable, while the first sync asks for each of them once more.
func (w *Worker) loadRefused(ctx context.Context) {
	missing, err := w.st.RefusedKinds(ctx)
	if err != nil {
		w.log.Error("garmin sync: read refused kinds", "err", err)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, kind := range healthKinds {
		if _, ok := missing[kind]; ok {
			w.unavailable = append(w.unavailable, kind)
		}
	}
	w.retryRefused = true
}

// Trigger asks for a sync. During a sync it queues one more (further requests
// are dropped); while throttled, not connected or rejected it does nothing.
func (w *Worker) Trigger() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.triggerLocked()
}

// triggerLocked queues a sync if the state allows one, and reports whether it
// did. w.mu must be held.
func (w *Worker) triggerLocked() bool {
	if !w.canSyncLocked() {
		return false
	}
	select {
	case w.trigger <- struct{}{}:
	default: // one is already pending
	}
	return true
}

// canSyncLocked reports whether the state allows a new sync request. w.mu
// must be held.
func (w *Worker) canSyncLocked() bool {
	switch w.state {
	case StateNotConnected, StateKeyRejected, StateThrottled:
		return false
	}
	return true
}

// TriggerIfStale asks for a sync when none is running and the last one ended
// at least staleAfter ago.
func (w *Worker) TriggerIfStale() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state != StateIdle && w.state != StateUpToDate {
		return
	}
	if w.now().Sub(w.lastRunEnd) < staleAfter {
		return
	}
	w.triggerLocked()
}

// Refresh gives skipped items another attempt and asks for a sync. Like
// Trigger, it does nothing while throttled, not connected or rejected.
func (w *Worker) Refresh() {
	w.mu.Lock()
	canSync := w.canSyncLocked()
	w.mu.Unlock()
	if !canSync {
		return
	}
	// Reset before triggering, so the sync sees the reset.
	ctx := context.Background()
	if err := w.st.ResetSkipped(ctx); err != nil {
		w.log.Error("garmin sync: reset skipped items", "err", err)
		return
	}
	w.updateSkipped(ctx)
	w.mu.Lock()
	w.retryRefused = true
	w.mu.Unlock()
	w.Trigger()
}

// FetchAnotherYear extends the history 12 months further back and asks for a
// sync that fetches it. It does nothing while an earlier extension, or the
// first backfill, is unfinished, so repeated presses add only one year.
func (w *Worker) FetchAnotherYear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.extend || !w.canSyncLocked() {
		return
	}
	// Read under w.mu: a sync clears w.extend under it only after saving the
	// extension, so this read sees either the flag or the saved extension.
	p, err := w.st.GetProgress(context.Background())
	if err != nil {
		w.log.Error("garmin sync: read progress", "err", err)
		return
	}
	if p.LastSyncAt.IsZero() || p.ActivitiesResumeAt != "" || p.HealthResumeAt != "" {
		return
	}
	if w.triggerLocked() {
		w.extend = true
	}
}

// Status returns the worker's current state.
func (w *Worker) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Status{
		State:        w.state,
		RetryAt:      w.retryAt,
		LastSyncAt:   w.lastSyncAt,
		SkippedItems: w.skipped,
		Unavailable:  slices.Clone(w.unavailable),
	}
}

// sync runs one sync to its end, waiting out throttles. It reports whether
// the worker should keep going: false once ctx ends or the key is rejected.
func (w *Worker) sync(ctx context.Context) bool {
	req := w.beginSync()
	w.counter.Reset()
	r := newSyncRun(w, ctx)
	if !req.retryRefused {
		for _, kind := range req.refused {
			r.refused[kind] = true
		}
	}
	err := w.startRun(r, req)
	for err == nil {
		err = r.pass()
		if !errors.Is(err, errThrottled) {
			break
		}
		err = w.waitOutThrottle(ctx)
	}
	return w.finish(ctx, r, err)
}

// syncRequest is what a sync was asked to do when it started.
type syncRequest struct {
	extend, retryRefused, retrying bool
	// refused holds the kinds Garmin refused before this sync.
	refused []string
}

// beginSync takes the pending request and marks the worker as syncing.
func (w *Worker) beginSync() syncRequest {
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-w.trigger: // this sync answers any request made before it started
	default:
	}
	req := syncRequest{
		extend: w.extend, retryRefused: w.retryRefused, retrying: w.retryingStart,
		refused: slices.Clone(w.unavailable),
	}
	w.retryRefused, w.retryingStart = false, false
	w.state = StateSyncing
	return req
}

// startRun starts r. A failed start is retried; a saved extension clears the
// request for it.
func (w *Worker) startRun(r *syncRun, req syncRequest) error {
	err := r.start(req.extend)
	switch {
	case err != nil:
		w.retryStart(req.retryRefused, req.retrying)
	case req.extend:
		w.mu.Lock()
		w.extend = false // saved by start
		w.mu.Unlock()
	}
	return err
}

// retryStart keeps what a sync that failed to start was asked to do (the
// extension stays in w.extend) and queues one more sync for it, unless that
// sync was itself the retry: a store that keeps failing waits for a trigger.
func (w *Worker) retryStart(retryRefused, retrying bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retryRefused = w.retryRefused || retryRefused
	if !retrying && w.triggerLocked() {
		w.retryingStart = true
	}
}

// waitOutThrottle waits throttleWait, or until ctx ends.
func (w *Worker) waitOutThrottle(ctx context.Context) error {
	w.setState(StateThrottled, w.now().Add(throttleWait))
	timer := time.NewTimer(throttleWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		w.setState(StateSyncing, time.Time{})
		return nil
	}
}

// finish records how the sync ended and reports whether to keep going.
func (w *Worker) finish(ctx context.Context, r *syncRun, err error) bool {
	if ctx.Err() != nil {
		return false // shutting down; progress is saved
	}
	state, keepGoing := StateIdle, true
	switch {
	case errors.Is(err, errKeyRejected):
		state, keepGoing = StateKeyRejected, false
	case err != nil:
		w.log.Error("garmin sync: stopped", "err", err)
	case r.complete():
		if err := r.markSynced(); err != nil {
			w.log.Error("garmin sync: save sync time", "err", err)
		} else {
			state = StateUpToDate
		}
	}
	w.updateSkipped(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state, w.retryAt = state, time.Time{}
	w.lastRunEnd = w.now()
	return keepGoing
}

func (w *Worker) setState(state string, retryAt time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state, w.retryAt = state, retryAt
}

func (w *Worker) setLastSyncAt(t time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastSyncAt = t
}

// updateSkipped refreshes the skipped item count shown by Status.
func (w *Worker) updateSkipped(ctx context.Context) {
	n, err := w.st.SkippedItems(ctx)
	if err != nil {
		w.log.Error("garmin sync: count skipped items", "err", err)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.skipped = n
}

// markUnavailable records that Garmin refuses to provide kind.
func (w *Worker) markUnavailable(kind string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.unavailable, kind) {
		w.unavailable = append(w.unavailable, kind)
	}
}

// markAvailable removes kind from the kinds Garmin refuses.
func (w *Worker) markAvailable(kind string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unavailable = slices.DeleteFunc(w.unavailable, func(k string) bool { return k == kind })
}
