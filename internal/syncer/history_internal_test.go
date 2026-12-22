package syncer

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// fetchHistory asks for a fetch history and waits until the worker settles.
func (harness *harness) fetchHistory(from string, resume bool) error {
	harness.t.Helper()
	var day time.Time
	if from != "" {
		day = mustDay(harness.t, from)
	}
	err := harness.worker.FetchHistory(day, resume)
	synctest.Wait()
	return err
}

// history returns the newest request's fetch_history rows by item type.
func (harness *harness) history() map[string]historyRow {
	harness.t.Helper()
	rows, err := getHistory(harness.t.Context(), harness.database)
	if err != nil {
		harness.t.Fatalf("getHistory: %v", err)
	}
	out := map[string]historyRow{}
	for _, row := range rows {
		out[row.itemType] = row
	}
	return out
}

// ranges returns the from..to of every call to method.
func ranges(fake *fakeGarmin, method string) []string {
	var out []string
	for _, made := range fake.callsOf(method) {
		out = append(out, made.From+".."+made.To)
	}
	return out
}

func TestFetchHistoryWalksMonths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.start()

		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}

		months := []string{"2026-10-15..2026-10-31", "2026-11-01..2026-11-30", "2026-12-01..2026-12-18"}
		for _, method := range []string{"Sleep", "Dailies", "HRV", "VO2Max", "Activities"} {
			if got := ranges(harness.fake, method); !slices.Equal(got, months) {
				t.Errorf("%s ranges = %v, want %v", method, got, months)
			}
		}
		calls := harness.fake.allCalls()
		firstActivities := slices.IndexFunc(calls, func(made call) bool { return made.Method == "Activities" })
		if slices.ContainsFunc(calls[firstActivities:], func(made call) bool { return made.Method != "Activities" }) {
			t.Errorf("a health call came after the first Activities call: %+v", calls)
		}
		var catchups []syncRow
		for _, row := range harness.syncRows() {
			if row.catchup {
				catchups = append(catchups, row)
			}
		}
		if len(catchups) != 1 || catchups[0].trigger != triggerFetchHistory || catchups[0].outcome != outcomeDone {
			t.Fatalf("catch-up rows = %+v, want one done fetch_history row", catchups)
		}
		var startedAt string
		if err := harness.database.SQL().QueryRowContext(t.Context(), `SELECT started_at FROM sync_log WHERE id = ?`, catchups[0].id).Scan(&startedAt); err != nil {
			t.Fatalf("read started_at: %v", err)
		}
		if want := dayStart(mustDay(t, "2026-12-18"), testZone()); startedAt != db.FormatTime(want) {
			t.Errorf("started_at = %s, want %s", startedAt, db.FormatTime(want))
		}
		if got := harness.results(catchups[0].id); !mapsEqual(got, allResults(succeeded)) {
			t.Errorf("results = %v, want every type succeeded", got)
		}
		if rows := allHistory(t, harness.database); len(rows) != len(itemTypes) {
			t.Errorf("fetch_history = %+v, want the request's %d rows kept", rows, len(itemTypes))
		}
		for itemType, row := range harness.history() {
			if !row.ended {
				t.Errorf("%s row not ended", itemType)
			}
		}
		harness.wantState(StateIdle)
	})
}

func TestFetchHistoryResumesAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Activities" && made.From == "2026-12-01" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		harness.start()
		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}

		harness.worker.Stop()
		synctest.Wait()

		if got := formatDay(harness.history()[typeActivities].checkpoint); got != "2026-12-01" {
			t.Errorf("activities checkpoint = %s, want 2026-12-01", got)
		}
		run := harness.lastRow()
		want := allResults(succeeded)
		want[typeActivities] = failedRetry
		if got := harness.results(run.id); run.catchup || run.outcome != outcomeStopped || !mapsEqual(got, want) {
			t.Errorf("run row = %+v with %v, want stopped, %v", run, got, want)
		}

		harness.fake.setHook(nil)
		before := len(harness.fake.callsOf("Activities"))
		if err := harness.fetchHistory("", true); err != nil {
			t.Fatalf("resume: %v", err)
		}
		resumed := ranges(harness.fake, "Activities")[before:]
		if want := []string{"2026-12-01..2026-12-18"}; !slices.Equal(resumed, want) {
			t.Errorf("resumed Activities = %v, want %v", resumed, want)
		}
		if got := len(harness.fake.callsOf("Sleep")); got != 3 {
			t.Errorf("Sleep called %d times, want 3 (done before the stop)", got)
		}
	})
}

func TestFetchHistoryRefusesSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Sleep" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		harness.start()
		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}

		if err := harness.fetchHistory("2026-09-01", false); !errors.Is(err, errHistoryRunning) {
			t.Errorf("second FetchHistory = %v, want errHistoryRunning", err)
		}
		if got := formatDay(harness.history()[health.TypeSleep].from); got != "2026-10-15" {
			t.Errorf("from = %s, want the first run's 2026-10-15", got)
		}
	})
}

func TestFetchHistoryResumeWithNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.start()

		if err := harness.fetchHistory("", true); !errors.Is(err, errNothingToResume) {
			t.Errorf("FetchHistory = %v, want errNothingToResume", err)
		}
		if rows := harness.syncRows(); len(rows) != 0 {
			t.Errorf("sync rows = %+v, want none", rows)
		}
	})
}

func TestFetchHistoryRefusedByState(t *testing.T) {
	for _, test := range []struct {
		name string
		// setUp brings the worker into the state; it starts the worker
		// when the state needs a run.
		setUp func(harness *harness)
		want  error
	}{
		{
			name: "throttled",
			setUp: func(harness *harness) {
				harness.caughtUp(localTime(harness.t, "2026-12-17", "07:00"))
				failSleep(harness.fake, garminconnect.ErrRateLimited)
				harness.start()
			},
			want: errHistoryThrottled,
		},
		{
			name: "key rejected",
			setUp: func(harness *harness) {
				harness.caughtUp(localTime(harness.t, "2026-12-17", "07:00"))
				failSleep(harness.fake, auth.ErrInvalidKey)
				harness.start()
			},
			want: errHistoryKeyRejected,
		},
		{
			name: "forbidden",
			setUp: func(harness *harness) {
				harness.caughtUp(localTime(harness.t, "2026-12-17", "07:00"))
				failSleep(harness.fake, garminconnect.ErrForbidden)
				harness.start()
			},
			want: errHistoryForbidden,
		},
		{
			name: "not connected",
			setUp: func(harness *harness) {
				harness.worker = newWorker(harness.database, nil, testZone(), slog.New(slog.NewTextHandler(io.Discard, nil)), harness.now)
				harness.start()
			},
			want: errNotConnected,
		},
		{
			name:  "sync queued",
			setUp: func(harness *harness) { harness.worker.Sync(triggerRefresh) }, // not started: the request waits
			want:  errSyncQueued,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				test.setUp(harness)

				if err := harness.fetchHistory("2026-10-15", false); !errors.Is(err, test.want) {
					t.Errorf("FetchHistory = %v, want %v", err, test.want)
				}
				if rows := harness.history(); len(rows) != 0 {
					t.Errorf("fetch_history = %+v, want none written", rows)
				}
			})
		})
	}
}

func TestFetchHistoryQueuedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		if err := harness.worker.FetchHistory(mustDay(t, "2026-10-15"), false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}

		if err := harness.worker.FetchHistory(mustDay(t, "2026-09-01"), false); !errors.Is(err, errHistoryRunning) {
			t.Errorf("second FetchHistory = %v, want errHistoryRunning", err)
		}
	})
}

func TestFetchHistoryNotRestartedByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		throttled := false
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Sleep" && made.From == "2026-11-01" && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		harness.start()
		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}
		harness.wantState(StateThrottled)
		calls := len(harness.fake.allCalls())

		advance(2 * throttleWait)
		if got := len(harness.fake.allCalls()); got != calls {
			t.Errorf("%d Garmin calls after the wait, want none (no run by itself)", got-calls)
		}

		if err := harness.fetchHistory("", true); err != nil {
			t.Fatalf("resume: %v", err)
		}
		sleeps := ranges(harness.fake, "Sleep")
		if want := []string{"2026-10-15..2026-10-31", "2026-11-01..2026-11-30", "2026-11-01..2026-11-30", "2026-12-01..2026-12-18"}; !slices.Equal(sleeps, want) {
			t.Errorf("Sleep ranges = %v, want %v", sleeps, want)
		}
		harness.wantState(StateIdle)
	})
}

func TestSyncIgnoresUnfinishedHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		if err := startFetchHistory(t.Context(), harness.database, harness.now(), mustDay(t, "2026-10-15"), mustDay(t, "2026-12-18")); err != nil {
			t.Fatalf("startFetchHistory: %v", err)
		}
		harness.start()

		harness.refresh()

		if calls := harness.fake.allCalls(); len(calls) != 0 {
			t.Errorf("Garmin calls = %+v, want none", calls)
		}
	})
}

func TestFetchHistoryFailedTypeGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Sleep" && made.From == "2026-11-01" {
				return errors.New("HTTP 500")
			}
			return nil
		})
		harness.start()

		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}

		if got := formatDay(harness.history()[health.TypeSleep].checkpoint); got != "2026-11-01" {
			t.Errorf("sleep checkpoint = %s, want 2026-11-01", got)
		}
		if got := ranges(harness.fake, "Dailies"); len(got) != 3 {
			t.Errorf("Dailies ranges = %v, want all 3 months", got)
		}
		for _, row := range harness.syncRows() {
			if row.catchup {
				t.Errorf("catch-up row %+v added, want none", row)
			}
		}
		if row := harness.lastRow(); row.outcome != outcomeFailed {
			t.Errorf("run row = %+v, want failed", row)
		}
	})
}

func TestNextSyncAfterHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-19", "08:00"))
		if err := startFetchHistory(t.Context(), harness.database, harness.now(), mustDay(t, "2026-12-01"), mustDay(t, "2026-12-18")); err != nil {
			t.Fatalf("startFetchHistory: %v", err)
		}
		id := harness.history()[health.TypeSleep].id
		if err := finishFetchHistory(t.Context(), harness.database, id, harness.now(), mustDay(t, "2026-12-18"), testZone()); err != nil {
			t.Fatalf("finishFetchHistory: %v", err)
		}

		harness.start()

		calls := harness.fake.allCalls()
		if len(calls) != len(itemTypes) {
			t.Errorf("calls = %+v, want one per type", calls)
		}
		for _, made := range calls {
			if made.From != "2026-12-18" || made.To != "2026-12-19" {
				t.Errorf("%s asked %s..%s, want 2026-12-18..2026-12-19", made.Method, made.From, made.To)
			}
		}
	})
}

func TestHistoryStoreErrors(t *testing.T) {
	failOn := func(table, event string) string {
		return "CREATE TRIGGER broken BEFORE " + event + " ON " + table + " BEGIN SELECT RAISE(ABORT, 'broken'); END"
	}
	for _, test := range []struct {
		name      string
		statement string
		resume    bool
		wantErr   bool   // FetchHistory itself fails
		wantLog   string // else the run logs this
	}{
		{name: "start", statement: failOn("fetch_history", "INSERT"), wantErr: true},
		{name: "resume read", statement: "DROP TABLE fetch_history", resume: true, wantErr: true},
		{name: "checkpoint", statement: failOn("fetch_history", "UPDATE OF checkpoint"), wantLog: "garmin sync: failed"},
		{name: "finish", statement: failOn("fetch_history", "UPDATE OF ended_at"), wantLog: "garmin sync: finish fetch history"},
		{name: "run row", statement: failOn("sync_log_detail", "INSERT"), wantLog: "garmin sync: start fetch history"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				harness.start()
				exec(t, harness.database, test.statement)

				err := harness.fetchHistory("2026-12-01", test.resume)

				if (err != nil) != test.wantErr {
					t.Errorf("FetchHistory = %v, want an error: %v", err, test.wantErr)
				}
				if test.wantLog != "" && !strings.Contains(harness.logs.String(), test.wantLog) {
					t.Errorf("logs lack %q:\n%s", test.wantLog, harness.logs.String())
				}
				harness.wantState(StateIdle)
			})
		})
	}
}

func TestHistoryRunReadError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		if err := harness.worker.FetchHistory(mustDay(t, "2026-12-01"), false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}
		exec(t, harness.database, "DROP TABLE fetch_history")

		harness.start()

		if !strings.Contains(harness.logs.String(), "garmin sync: read fetch history") {
			t.Errorf("logs lack the read error:\n%s", harness.logs.String())
		}
		harness.wantState(StateIdle)
	})
}

func TestHistoryQueriesRejectBadStoredValues(t *testing.T) {
	database := openTestDB(t)
	exec(t, database, `INSERT INTO fetch_history (fetch_history_id, item_type, from_day, to_day, checkpoint) VALUES (1, 'sleep', 'bad', '2026-12-18', '2026-12-01')`)
	if _, err := getHistory(t.Context(), database); err == nil {
		t.Error("getHistory read a bad day")
	}
}

func TestResumedHistoryEndsHealthAtToDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Sleep" && made.From == "2026-12-01" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		harness.start()
		if err := harness.fetchHistory("2026-11-15", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}
		harness.worker.Stop()
		synctest.Wait()
		harness.fake.setHook(nil)

		advance(24 * time.Hour)
		if err := harness.fetchHistory("", true); err != nil {
			t.Fatalf("resume: %v", err)
		}

		sleeps := ranges(harness.fake, "Sleep")
		if last := sleeps[len(sleeps)-1]; last != "2026-12-01..2026-12-18" {
			t.Errorf("last Sleep range = %s, want 2026-12-01..2026-12-18 (to_day)", last)
		}
		activities := ranges(harness.fake, "Activities")
		if last := activities[len(activities)-1]; last != "2026-12-01..2026-12-19" {
			t.Errorf("last Activities range = %s, want 2026-12-01..2026-12-19 (today)", last)
		}
	})
}

// allHistory returns every fetch_history row, oldest request first.
func allHistory(t *testing.T, database *db.DB) []historyRow {
	t.Helper()
	rows, err := database.SQL().QueryContext(
		t.Context(),
		`SELECT fetch_history_id, item_type, checkpoint, ended_at IS NOT NULL FROM fetch_history ORDER BY fetch_history_id, item_type`,
	)
	out, err := db.ScanAll(rows, err, func(rows *sql.Rows) (historyRow, error) {
		var row historyRow
		var checkpoint string
		if err := rows.Scan(&row.id, &row.itemType, &checkpoint, &row.ended); err != nil {
			return row, err
		}
		var err error
		row.checkpoint, err = parseDay(checkpoint)
		return row, err
	})
	if err != nil {
		t.Fatalf("read fetch_history: %v", err)
	}
	return out
}

// blockSleepFrom makes Sleep calls from day wait until their run is stopped.
func blockSleepFrom(fake *fakeGarmin, day string) {
	fake.setHook(func(ctx context.Context, made call) error {
		if made.Method == "Sleep" && made.From == day {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
}

func TestFetchHistoryKeepsRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.start()
		if err := harness.fetchHistory("2026-12-01", false); err != nil {
			t.Fatalf("first FetchHistory: %v", err)
		}
		first := allHistory(t, harness.database)

		advance(time.Second)
		if err := harness.fetchHistory("2026-11-01", false); err != nil {
			t.Fatalf("second FetchHistory: %v", err)
		}

		rows := allHistory(t, harness.database)
		if len(rows) != 2*len(itemTypes) {
			t.Fatalf("fetch_history = %+v, want two requests of %d rows", rows, len(itemTypes))
		}
		if !slices.Equal(rows[:len(itemTypes)], first) {
			t.Errorf("first request = %+v, want unchanged %+v", rows[:len(itemTypes)], first)
		}
		second := rows[len(itemTypes)]
		if second.id <= first[0].id || !second.ended {
			t.Errorf("second request row = %+v, want a higher id than %d and ended", second, first[0].id)
		}
		if want := localTime(t, "2026-12-18", "08:00").UnixMilli(); first[0].id != want {
			t.Errorf("first id = %d, want the request time in ms %d", first[0].id, want)
		}
	})
}

func TestResumeReadsNewestRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		blockSleepFrom(harness.fake, "2026-11-01")
		harness.start()
		if err := harness.fetchHistory("2026-10-15", false); err != nil {
			t.Fatalf("October FetchHistory: %v", err)
		}
		harness.worker.Stop()
		synctest.Wait()
		october := allHistory(t, harness.database)

		advance(time.Second)
		blockSleepFrom(harness.fake, "2026-12-01")
		if err := harness.fetchHistory("2026-12-01", false); err != nil {
			t.Fatalf("December FetchHistory: %v", err)
		}
		harness.worker.Stop()
		synctest.Wait()

		harness.fake.setHook(nil)
		before := len(harness.fake.callsOf("Sleep"))
		if err := harness.fetchHistory("", true); err != nil {
			t.Fatalf("resume: %v", err)
		}

		if got := ranges(harness.fake, "Sleep")[before:]; !slices.Equal(got, []string{"2026-12-01..2026-12-18"}) {
			t.Errorf("resumed Sleep = %v, want only December", got)
		}
		if got := allHistory(t, harness.database)[:len(itemTypes)]; !slices.Equal(got, october) {
			t.Errorf("October request = %+v, want unchanged %+v", got, october)
		}
	})
}

func TestResumeAfterFinishedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.start()
		if err := harness.fetchHistory("2026-12-01", false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}
		rows := len(harness.syncRows())

		if err := harness.fetchHistory("", true); !errors.Is(err, errNothingToResume) {
			t.Errorf("resume = %v, want errNothingToResume", err)
		}
		if got := len(harness.syncRows()); got != rows {
			t.Errorf("%d sync rows after the refused resume, want %d", got, rows)
		}
	})
}

func TestEndedRequestRunsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		if err := harness.worker.FetchHistory(mustDay(t, "2026-12-01"), false); err != nil {
			t.Fatalf("FetchHistory: %v", err)
		}
		exec(t, harness.database, "UPDATE fetch_history SET ended_at = '2026-12-18T06:00:00.000000000Z'")

		harness.start()

		for _, row := range harness.syncRows() {
			if row.trigger == triggerFetchHistory {
				t.Errorf("sync row %+v, want no fetch history run", row)
			}
		}
	})
}
