package syncer

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// harness runs a worker on a fresh database and fake Garmin. Use it inside a
// synctest bubble: its clock starts at startAt and moves with the bubble's.
type harness struct {
	t        *testing.T
	database *db.DB
	fake     *fakeGarmin
	worker   *Worker
	now      func() time.Time
	logs     *lockedBuffer
}

// lockedBuffer is a log destination safe to read while the worker writes.
type lockedBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.Write(data)
}

func (buffer *lockedBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.String()
}

func newHarness(t *testing.T, startAt time.Time) *harness {
	t.Helper()
	database := openTestDB(t)
	fake := newFakeGarmin(t)
	start := time.Now()
	now := func() time.Time { return startAt.Add(time.Since(start)) }
	logs := &lockedBuffer{}
	return &harness{
		t:        t,
		database: database,
		fake:     fake,
		worker:   newWorker(database, fake, testZone(), slog.New(slog.NewTextHandler(logs, nil)), now),
		now:      now,
		logs:     logs,
	}
}

// start runs the worker until the test ends and waits until it settles. The
// returned stop ends it, as a shutdown does.
func (harness *harness) start() (stop func()) {
	ctx, cancel := context.WithCancel(harness.t.Context())
	done := make(chan struct{})
	go func() {
		harness.worker.run(ctx)
		close(done)
	}()
	synctest.Wait()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	harness.t.Cleanup(stop)
	return stop
}

// refresh asks for a sync and waits until the worker settles.
func (harness *harness) refresh() {
	harness.worker.Sync(triggerRefresh)
	synctest.Wait()
}

// advance moves the bubble's clock on by duration and lets the worker settle.
func advance(duration time.Duration) {
	time.Sleep(duration)
	synctest.Wait()
}

// caughtUp adds a finished catch-up at at in which every type succeeded.
func (harness *harness) caughtUp(at time.Time) {
	harness.t.Helper()
	results := map[string]result{}
	for _, itemType := range itemTypes {
		results[itemType] = succeeded
	}
	addSync(harness.t, harness.database, at, true, results)
}

// syncRow is one sync_log row.
type syncRow struct {
	id      int64
	trigger string
	catchup bool
	outcome string
	ended   bool
	errorID int64
}

// syncRows returns the sync_log rows, oldest first.
func (harness *harness) syncRows() []syncRow {
	harness.t.Helper()
	rows, err := harness.database.SQL().QueryContext(
		harness.t.Context(),
		`SELECT id, trigger, catchup, outcome, ended_at IS NOT NULL, error_id FROM sync_log ORDER BY id`,
	)
	out, err := db.ScanAll(rows, err, func(rows *sql.Rows) (row syncRow, err error) {
		var errorID sql.NullInt64
		err = rows.Scan(&row.id, &row.trigger, &row.catchup, &row.outcome, &row.ended, &errorID)
		row.errorID = errorID.Int64
		return row, err
	})
	if err != nil {
		harness.t.Fatalf("read sync_log: %v", err)
	}
	return out
}

// lastRow returns the newest sync_log row.
func (harness *harness) lastRow() syncRow {
	harness.t.Helper()
	rows := harness.syncRows()
	if len(rows) == 0 {
		harness.t.Fatal("no sync_log row")
	}
	return rows[len(rows)-1]
}

// results returns the detail rows of sync id, by item type.
func (harness *harness) results(id int64) map[string]result {
	harness.t.Helper()
	out := map[string]result{}
	for _, itemType := range itemTypes {
		var got result
		err := harness.database.SQL().QueryRowContext(
			harness.t.Context(),
			`SELECT success, retry FROM sync_log_detail WHERE sync_id = ? AND item_type = ?`,
			id,
			itemType,
		).Scan(&got.success, &got.retry)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			harness.t.Fatalf("read detail: %v", err)
		}
		out[itemType] = got
	}
	return out
}

func (harness *harness) wantState(want string) {
	harness.t.Helper()
	if got := harness.worker.Status(harness.t.Context()).State; got != want {
		harness.t.Errorf("State = %q, want %q", got, want)
	}
}

// failSleep makes every Sleep call fail with err.
func failSleep(fake *fakeGarmin, err error) {
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Sleep" {
			return err
		}
		return nil
	})
}

func allResults(want result) map[string]result {
	out := map[string]result{}
	for _, itemType := range itemTypes {
		out[itemType] = want
	}
	return out
}

func TestJobOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))

		harness.start()

		var methods []string
		for _, made := range harness.fake.allCalls() {
			methods = append(methods, made.Method)
		}
		if want := []string{"Sleep", "Dailies", "HRV", "VO2Max", "Activities"}; !slices.Equal(methods, want) {
			t.Errorf("calls = %v, want %v", methods, want)
		}
	})
}

func TestFirstSyncOfDayCatchesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))

		harness.start()

		row := harness.lastRow()
		if row.trigger != triggerServerStart || !row.catchup || row.outcome != outcomeDone {
			t.Errorf("sync row = %+v, want a done server_start catch-up", row)
		}
		for _, made := range harness.fake.allCalls() {
			if made.From != "2026-12-17" || made.To != "2026-12-18" {
				t.Errorf("%s asked %s..%s, want 2026-12-17..2026-12-18", made.Method, made.From, made.To)
			}
		}
		if got, want := harness.results(row.id), allResults(succeeded); !mapsEqual(got, want) {
			t.Errorf("results = %v, want %v", got, want)
		}
		harness.wantState(StateIdle)
	})
}

func mapsEqual(a, b map[string]result) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, ok := b[key]; !ok || other != value {
			return false
		}
	}
	return true
}

func TestLaterSyncIsTodayOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.start()
		before := len(harness.fake.allCalls())

		harness.refresh()

		later := harness.fake.allCalls()[before:]
		var methods []string
		for _, made := range later {
			methods = append(methods, made.Method)
			if made.From != "2026-12-18" || made.To != "2026-12-18" {
				t.Errorf("%s asked %s..%s, want 2026-12-18 only", made.Method, made.From, made.To)
			}
		}
		if want := []string{"Sleep", "Dailies", "HRV", "Activities"}; !slices.Equal(methods, want) {
			t.Errorf("calls = %v, want %v", methods, want)
		}
		if row := harness.lastRow(); row.catchup || row.trigger != triggerRefresh || row.outcome != outcomeDone {
			t.Errorf("sync row = %+v, want a done refresh that is not a catch-up", row)
		}
	})
}

func TestFailedTypeRetriedThenSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		failSleep(harness.fake, errors.New("HTTP 500"))
		harness.start()
		harness.refresh()
		harness.refresh()
		if got := len(harness.fake.callsOf("Sleep")); got != 3 {
			t.Fatalf("Sleep called %d times in 3 syncs, want 3", got)
		}
		if row := harness.lastRow(); row.outcome != outcomeFailed {
			t.Errorf("outcome = %q, want failed", row.outcome)
		}

		harness.refresh()
		if got := len(harness.fake.callsOf("Sleep")); got != 3 {
			t.Errorf("Sleep called on the 4th sync (%d calls), want skipped", got)
		}

		harness.fake.setHook(nil)
		advance(24 * time.Hour)
		harness.refresh()
		calls := harness.fake.callsOf("Sleep")
		if last := calls[len(calls)-1]; len(calls) != 4 || last.From != "2026-12-17" || last.To != "2026-12-19" {
			t.Errorf("next day Sleep calls = %+v, want a 4th for 2026-12-17..2026-12-19", calls)
		}
	})
}

func TestThrottleMarksRetryAndRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		throttled := false
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Sleep" && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		harness.start()

		row := harness.lastRow()
		if got, want := harness.results(row.id), allResults(failedRetry); !mapsEqual(got, want) {
			t.Errorf("results = %v, want every type retry", got)
		}
		if row.outcome != outcomeFailed || !row.ended {
			t.Errorf("sync row = %+v, want ended and failed", row)
		}
		if got := len(harness.fake.allCalls()); got != 1 {
			t.Errorf("%d Garmin calls, want 1 (the sync ends at the throttle)", got)
		}
		harness.wantState(StateThrottled)
		if got, want := harness.worker.Status(t.Context()).RetryAt, harness.now().Add(throttleWait); !got.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", got, want)
		}

		harness.refresh()
		harness.worker.Stop()
		synctest.Wait()
		if got := len(harness.syncRows()); got != 2 {
			t.Errorf("%d sync rows before RetryAt, want 2 (the seed and the throttled one)", got)
		}

		advance(throttleWait)
		if row := harness.lastRow(); row.trigger != triggerThrottleRetry || row.outcome != outcomeDone {
			t.Errorf("sync row after the wait = %+v, want a done throttle_retry", row)
		}
		harness.wantState(StateIdle)
		if got := len(harness.syncRows()); got != 3 {
			t.Errorf("%d sync rows, want 3 (refresh during the wait ignored)", got)
		}
	})
}

func TestRunEndingErrorsStopUntilRestart(t *testing.T) {
	for _, test := range []struct {
		name   string
		garmin error
		state  string
	}{
		{"forbidden", garminconnect.ErrForbidden, StatePermissionsError},
		{"rejected key", auth.ErrInvalidKey, StateKeyRejected},
		{"401", garminconnect.ErrUnauthorized, StateKeyRejected},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
				failSleep(harness.fake, test.garmin)
				harness.start()

				harness.wantState(test.state)
				row := harness.lastRow()
				if row.outcome != outcomeFailed || row.errorID == 0 {
					t.Errorf("sync row = %+v, want failed with its error row", row)
				}
				calls := len(harness.fake.allCalls())
				harness.refresh()
				advance(throttleWait)
				if got := len(harness.fake.allCalls()); got != calls {
					t.Errorf("%d Garmin calls after the stop, want none", got-calls)
				}
				harness.wantState(test.state)
			})
		})
	}
}

func TestStopMarksRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Activities" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		harness.start()
		harness.wantState(StateSyncing)

		harness.worker.Stop()
		synctest.Wait()

		row := harness.lastRow()
		want := allResults(succeeded)
		want[typeActivities] = failedRetry
		if got := harness.results(row.id); !mapsEqual(got, want) {
			t.Errorf("results = %v, want %v", got, want)
		}
		if row.outcome != outcomeStopped || !row.ended {
			t.Errorf("sync row = %+v, want ended, stopped_by_user", row)
		}
		harness.wantState(StateIdle)
	})
}

func TestShutdownLeavesTheSyncOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Activities" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		stop := harness.start()

		stop()

		if row := harness.lastRow(); row.ended {
			t.Errorf("sync row = %+v, want it left open for the next start", row)
		}
	})
}

func TestRestartClosesUnfinishedSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		openID, err := startSync(t.Context(), harness.database, triggerAppOpen, true, localTime(t, "2026-12-18", "07:00"), []string{health.TypeSleep})
		if err != nil {
			t.Fatalf("startSync: %v", err)
		}

		harness.start()

		rows := harness.syncRows()
		if len(rows) != 3 {
			t.Fatalf("sync rows = %+v, want the seed, the closed one and a new one", rows)
		}
		closed := rows[1]
		if closed.id != openID || !closed.ended || closed.outcome != outcomeFailed || closed.errorID == 0 {
			t.Errorf("unfinished row = %+v, want ended, failed, with its error", closed)
		}
		if got := harness.results(openID)[health.TypeSleep]; got != failedRetry {
			t.Errorf("sleep = %+v, want retry", got)
		}
		errorRows := syncErrors(t, harness.database)
		if len(errorRows) != 1 || errorRows[0].code != codeInterrupted || errorRows[0].linkID != openID {
			t.Errorf("errors = %+v, want one interrupted row for sync %d", errorRows, openID)
		}
		if rows[2].trigger != triggerServerStart {
			t.Errorf("next row = %+v, want a server_start sync", rows[2])
		}
	})
}

func TestFreshInstallDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))

		harness.start()
		harness.refresh()

		if rows := harness.syncRows(); len(rows) != 0 {
			t.Errorf("sync rows = %+v, want none", rows)
		}
		if calls := harness.fake.allCalls(); len(calls) != 0 {
			t.Errorf("Garmin calls = %+v, want none", calls)
		}
		harness.wantState(StateIdle)
	})
}

func TestTodayFixedAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "23:59"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Sleep" {
				time.Sleep(2 * time.Minute)
			}
			return nil
		})

		harness.start()

		for _, made := range harness.fake.allCalls() {
			if made.To != "2026-12-18" {
				t.Errorf("%s asked up to %s, want 2026-12-18", made.Method, made.To)
			}
		}
	})
}

func TestStatusLastSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.start()

		status := harness.worker.Status(t.Context())
		last, err := getLastSync(t.Context(), harness.database)
		if err != nil {
			t.Fatalf("getLastSync: %v", err)
		}
		if status.LastSyncID != last.id || !status.LastSyncAt.Equal(last.endAt) || status.LastSyncDone != last.done || !last.done {
			t.Errorf("status = %+v, want the done last sync %+v", status, last)
		}
	})
}

func TestSyncIgnoredWhileSyncing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Activities" {
				<-release
			}
			return nil
		})
		harness.start()

		harness.refresh()
		harness.fake.setHook(nil)
		close(release)
		synctest.Wait()

		if got := len(harness.syncRows()); got != 2 {
			t.Errorf("%d sync rows, want 2 (refresh during the sync ignored)", got)
		}
	})
}

func TestNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openTestDB(t)
		worker := newWorker(database, nil, testZone(), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			worker.run(ctx)
			close(done)
		}()
		synctest.Wait()

		worker.Sync(triggerRefresh)
		synctest.Wait()
		if got := worker.Status(t.Context()).State; got != StateNotConnected {
			t.Errorf("State = %q, want not_connected", got)
		}
		cancel()
		<-done
	})
}

func TestShutdownDuringThrottleWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		failSleep(harness.fake, garminconnect.ErrRateLimited)
		stop := harness.start()
		harness.wantState(StateThrottled)

		returned := make(chan struct{})
		go func() {
			stop()
			close(returned)
		}()
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatal("run did not return while waiting out a throttle")
		}
	})
}

// TestStoreErrorsAreLogged breaks one database write or read at a time: the
// worker logs it and carries on.
func TestStoreErrorsAreLogged(t *testing.T) {
	failOn := func(table, event string) string {
		return "CREATE TRIGGER broken BEFORE " + event + " ON " + table + " BEGIN SELECT RAISE(ABORT, 'broken'); END"
	}
	for _, test := range []struct {
		name       string
		openSync   bool  // leave an unfinished sync for run to close
		garmin     error // Sleep's error, if any
		statements []string
		wantLogs   []string
	}{
		{name: "plan", statements: []string{"DROP TABLE health_days"}, wantLogs: []string{"garmin sync: plan"}},
		{name: "start", statements: []string{failOn("sync_log_detail", "INSERT")}, wantLogs: []string{"garmin sync: start"}},
		{name: "record success", statements: []string{failOn("sync_log_detail", "UPDATE OF success")}, wantLogs: []string{"record success"}},
		{name: "finish", statements: []string{failOn("sync_log", "UPDATE OF ended_at")}, wantLogs: []string{"garmin sync: finish"}},
		{
			name:       "mark retry",
			garmin:     garminconnect.ErrRateLimited,
			statements: []string{failOn("sync_log_detail", "UPDATE OF retry")},
			wantLogs:   []string{"garmin sync: mark retry"},
		},
		{name: "previous sync", statements: []string{"DROP TABLE sync_log_detail", "DROP TABLE sync_log"}, wantLogs: []string{"read previous sync"}},
		{
			name:     "interrupted sync",
			openSync: true,
			statements: []string{
				failOn("sync_log_detail", "UPDATE OF retry"),
				strings.Replace(failOn("errors", "INSERT"), "broken", "broken_errors", 1),
				strings.Replace(failOn("sync_log", "UPDATE OF ended_at"), "broken", "broken_end", 1),
			},
			wantLogs: []string{"mark interrupted sync retry", "record interrupted sync", "close interrupted sync"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
				if test.openSync {
					if _, err := startSync(t.Context(), harness.database, triggerAppOpen, true, localTime(t, "2026-12-18", "07:00"), []string{health.TypeSleep}); err != nil {
						t.Fatalf("startSync: %v", err)
					}
				}
				if test.garmin != nil {
					failSleep(harness.fake, test.garmin)
				}
				for _, statement := range test.statements {
					exec(t, harness.database, statement)
				}

				harness.start()

				for _, want := range test.wantLogs {
					if !strings.Contains(harness.logs.String(), want) {
						t.Errorf("logs lack %q:\n%s", want, harness.logs.String())
					}
				}
			})
		})
	}
}

func TestStatusLogsStoreErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		exec(t, harness.database, "DROP TABLE sync_log_detail")

		status := harness.worker.Status(t.Context())

		if status.State != StateIdle || !strings.Contains(harness.logs.String(), "read last sync") {
			t.Errorf("status = %+v, logs %q; want idle and the read error logged", status, harness.logs.String())
		}
	})
}
