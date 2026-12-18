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
	requests chan request // capacity 1
	mutex    sync.Mutex   // guards state, retryAt, stopRun
	state    string
	retryAt  time.Time
	stopRun  context.CancelFunc // ends the running sync; nil when none runs
}

// request is one asked-for run.
type request struct {
	trigger string
	history *historyRequest // nil for a normal sync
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
		state:    state,
	}
}

// run closes an unfinished previous sync, syncs with trigger server_start,
// then handles one request (a sync or a fetch history) at a time until ctx
// ends. After a throttled sync it waits throttleWait and syncs again by itself. With StateNotConnected it only
// waits for ctx.
func (worker *Worker) run(ctx context.Context) {
	if worker.garmin == nil {
		<-ctx.Done()
		return
	}
	worker.closePreviousSync(ctx)
	next := request{trigger: triggerServerStart}
	for {
		if next.history != nil {
			// A throttled fetch history is not run again by itself.
			worker.executeFetchHistory(ctx, *next.history)
		} else {
			worker.executeSync(ctx, next.trigger)
			if worker.currentState() == StateThrottled {
				if !wait(ctx, throttleWait) {
					return
				}
				next = request{trigger: triggerThrottleRetry}
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case next = <-worker.requests:
		}
	}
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

// Stop ends the running sync, if any. During a throttle wait it does nothing.
func (worker *Worker) Stop() {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()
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
	worker.state = state
	worker.retryAt = retryAt
	worker.stopRun = nil
}
