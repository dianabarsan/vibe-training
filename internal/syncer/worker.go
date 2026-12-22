package syncer

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// Worker states (Status.State).
const (
	StateNotConnected     = "not_connected"     // no Garmin key configured
	StateIdle             = "idle"              // no run going; takes a request
	StateSyncing          = "syncing"           // a sync or fetch history runs
	StateThrottled        = "throttled"         // waiting until Status.RetryAt
	StateKeyRejected      = "key_rejected"      // 401; stopped until restart
	StatePermissionsError = "permissions_error" // 403; stopped until restart
)

// Triggers (sync_log.trigger).
const (
	triggerServerStart   = "server_start"
	triggerAppOpen       = "app_open"
	triggerTimer         = "timer"
	triggerRefresh       = "refresh"
	triggerNewChat       = "new_chat"
	triggerThrottleRetry = "throttle_retry"
)

// throttleWait is how long the worker waits after a throttle before it syncs
// again by itself.
const throttleWait = 5 * time.Minute

// Status is the worker's state, for the sync-status route and for chat.
type Status struct {
	State        string
	RetryAt      time.Time // while throttled
	LastSyncAt   time.Time // lastSync.endAt
	LastSyncID   int64     // lastSync.id
	LastSyncDone bool      // lastSync.done
}

// Worker runs the Garmin syncs, one at a time.
type Worker struct {
	database *db.DB
	garmin   garminconnector.Garmin
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	requests chan request  // capacity 1
	wake     chan struct{} // capacity 1; a refresh was asked for
	mutex    sync.Mutex    // guards state, retryAt, stopRun, refreshes
	state    string
	retryAt  time.Time
	stopRun  context.CancelFunc // ends the running sync; nil when none runs
	// refreshes are the activity ids waiting for a refresh, oldest first.
	refreshes []int64
}

// request is one asked-for run.
type request struct {
	trigger string
	history *historyRequest // nil for a normal sync
	refresh int64           // activity id; 0 when not a refresh
}

// newWorker returns a worker that syncs garmin into database, with days in
// location. A nil garmin means no Garmin key is configured: the worker does
// nothing.
func newWorker(database *db.DB, garmin garminconnector.Garmin, location *time.Location, log *slog.Logger, now func() time.Time) *Worker {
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
		requests: make(chan request, 1),
		wake:     make(chan struct{}, 1),
		state:    state,
	}
}

// run closes an unfinished previous sync, syncs with trigger server_start,
// then handles one request (a sync, a fetch history or a refresh) at a time
// until ctx ends; refreshes wait for a sync or fetch history already asked
// for. After a throttled sync it waits throttleWait and syncs again by
// itself. With StateNotConnected it only waits for ctx.
func (worker *Worker) run(ctx context.Context) {
	if worker.garmin == nil {
		<-ctx.Done()
		return
	}
	worker.closePreviousSync(ctx)
	next := request{trigger: triggerServerStart}
	for {
		switch {
		case next.refresh != 0:
			// A throttled refresh, like a fetch history, is not run again by itself.
			worker.executeRefresh(ctx, next.refresh)
		case next.history != nil:
			worker.executeFetchHistory(ctx, *next.history)
		default:
			worker.executeSync(ctx, next.trigger)
			if worker.currentState() == StateThrottled {
				if !wait(ctx, throttleWait) {
					return
				}
				next = request{trigger: triggerThrottleRetry}
				continue
			}
		}
		var ok bool
		if next, ok = worker.nextRequest(ctx); !ok {
			return
		}
	}
}

// nextRequest waits for the next request: a sync or a fetch history asked
// for first, then the oldest waiting refresh. A queued request goes first
// because Sync and FetchHistory check the state only when asked: a refresh
// that ends throttled drops the refreshes left, and nothing else may run.
// ok is false once ctx ends.
func (worker *Worker) nextRequest(ctx context.Context) (next request, ok bool) {
	for ctx.Err() == nil {
		select {
		case next = <-worker.requests:
			return next, true
		default:
		}
		if id, ok := worker.takeRefresh(); ok {
			return request{trigger: triggerActivityRefresh, refresh: id}, true
		}
		select {
		case <-ctx.Done():
		case <-worker.wake:
		case next = <-worker.requests:
			return next, true
		}
	}
	return request{}, false
}

// wait waits duration and reports whether ctx is still going.
func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// closePreviousSync ends a sync the server stopped in the middle of: its
// failed types become retry, and an errors row with code interrupted is linked.
func (worker *Worker) closePreviousSync(ctx context.Context) {
	id, ended, found, err := getPreviousSync(ctx, worker.database)
	if err != nil {
		worker.log.Error("garmin sync: read previous sync", "err", err)
		return
	}
	if !found || ended {
		return
	}
	if err := retryFailed(ctx, worker.database, id); err != nil {
		worker.log.Error("garmin sync: mark interrupted sync retry", "sync", id, "err", err)
	}
	errorID, err := errorlog.Add(ctx, worker.database.SQL(), errorlog.Error{
		At:      worker.now(),
		Type:    "sync",
		Code:    codeInterrupted,
		Message: "the server stopped before the sync ended",
		LinkID:  id,
	})
	if err != nil {
		worker.log.Error("garmin sync: record interrupted sync", "sync", id, "err", err)
	}
	if err := finishSync(ctx, worker.database, id, outcomeFailed, worker.now(), errorID); err != nil {
		worker.log.Error("garmin sync: close interrupted sync", "sync", id, "err", err)
	}
}

// Sync asks for a sync, recorded with trigger. It is ignored unless the state
// is idle, or throttled with RetryAt passed, and when one is already asked for.
func (worker *Worker) Sync(trigger string) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	allowed := worker.state == StateIdle ||
		worker.state == StateThrottled && !worker.now().Before(worker.retryAt)
	if !allowed {
		return
	}
	select {
	case worker.requests <- request{trigger: trigger}:
	default: // one is already asked for
	}
}

// Stop ends the running sync, if any, and clears the waiting run refreshes
// (owner, 2026-12-22). During a throttle wait it only clears them.
func (worker *Worker) Stop() {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.refreshes = nil
	if worker.stopRun != nil {
		worker.stopRun()
	}
}

// Status returns the worker's state and its last sync.
func (worker *Worker) Status(ctx context.Context) Status {
	last, err := getLastSync(ctx, worker.database)
	if err != nil {
		worker.log.Error("garmin sync: read last sync", "err", err)
	}
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	return Status{
		State:        worker.state,
		RetryAt:      worker.retryAt,
		LastSyncAt:   last.endAt,
		LastSyncID:   last.id,
		LastSyncDone: last.done,
	}
}

func (worker *Worker) currentState() string {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	return worker.state
}

// begin marks a run as going; stop ends it.
func (worker *Worker) begin(stop context.CancelFunc) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	worker.state = StateSyncing
	worker.retryAt = time.Time{}
	worker.stopRun = stop
}

// end marks the run as over, leaving state and retryAt.
func (worker *Worker) end(state string, retryAt time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
	if state != StateIdle {
		worker.refreshes = nil // a run-ending error drops the waiting refreshes
	}
	worker.state = state
	worker.retryAt = retryAt
	worker.stopRun = nil
}
