package garminsync_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestSyncRecordsRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.addHealthDays(day(-1))

		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerAppOpen)
		synctest.Wait()

		if rows := harness.syncRows(); len(rows) != 2 {
			t.Fatalf("syncs = %+v, want the server start's and the app open's", rows)
		}
		got := harness.lastSync()
		at := base.Add(time.Hour)
		if !got.StartedAt.Equal(at) || !got.EndedAt.Equal(at) {
			t.Errorf("sync ran %v to %v, want %v", got.StartedAt, got.EndedAt, at)
		}
		got.StartedAt, got.EndedAt = time.Time{}, time.Time{}
		want := db.Sync{
			ID:         got.ID,
			Trigger:    "app_open",
			FromDay:    day(-2),
			ToDay:      day(0),
			Outcome:    "done",
			Activities: 1,
			HealthDays: 1,
			Splits:     1,
		}
		if got != want {
			t.Errorf("sync = %+v, want %+v", got, want)
		}
	})
}

func TestServerStartSyncIsRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)

		rows := harness.syncRows()
		if len(rows) != 1 || rows[0].Trigger != "server_start" || rows[0].Outcome != "done" {
			t.Errorf("syncs = %+v, want one done server_start sync", rows)
		}
		if rows[0].FromDay != day(-365) || rows[0].ToDay != day(0) {
			t.Errorf("window = %s to %s, want the backfill %s to %s", rows[0].FromDay, rows[0].ToDay, day(-365), day(0))
		}
	})
}

func TestThrottleIsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)
		advance(5 * time.Minute)

		row := harness.lastSync()
		if row.Outcome != "done" || row.ErrorID != 0 {
			t.Errorf("sync = %+v, want done without an error", row)
		}
		recorded := harness.syncErrors()
		if len(recorded) != 1 || recorded[0].Type != "sync" || recorded[0].Code != "throttled" ||
			recorded[0].LinkID != row.ID || !strings.Contains(recorded[0].Message, "rate limit") {
			t.Fatalf("errors = %+v, want one throttle linked to sync %d", recorded, row.ID)
		}
		want := errorDetail{Phase: "health", Item: "daily:" + day(-2), RequestsSoFar: 2}
		if got := detailOf(t, recorded[0]); got != want {
			t.Errorf("detail = %+v, want %+v", got, want)
		}
	})
}

func TestItemFailureFailsTheSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(harness, &failing)

		harness.run(harness.worker)

		recorded := harness.wantFailedWith(harness.lastSync(), "failed")
		want := errorDetail{Phase: "splits", Item: db.SplitsItem(7), Attempt: 1, RequestsSoFar: 66}
		if got := detailOf(t, recorded); got != want || !strings.Contains(recorded.Message, "server error") {
			t.Errorf("error = %+v, detail %+v; want detail %+v", recorded, got, want)
		}
		harness.wantState("up_to_date") // every day was fetched; only the splits wait
	})
}

func TestItemDumpedAfterThreeAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failing := true
		failRunSplitsThreeSyncs(harness, &failing)

		rows := harness.syncRows()
		if len(rows) != 3 || rows[0].Outcome != "done" || rows[1].Outcome != "failed" || rows[2].Outcome != "failed" {
			t.Fatalf("syncs = %+v, want failed, failed, then done", rows)
		}
		if detail := detailOf(t, harness.syncErrors()[0]); detail.Attempt != 3 {
			t.Errorf("last error detail = %+v, want attempt 3", detail)
		}
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mSeries)); count != 3 {
			t.Errorf("series requests = %d, want 3 (dumped after the third)", count)
		}
		if row := harness.lastSync(); row.Outcome != "done" {
			t.Errorf("sync after the dump = %+v, want done", row)
		}
	})
}

func TestShutdownFailsSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		holdActivitiesFrom(harness, day(-308))
		stop := harness.run(harness.worker)

		stop()

		recorded := harness.wantFailedWith(harness.lastSync(), "interrupted")
		if recorded.Message != "server stopped during sync" {
			t.Errorf("message = %q", recorded.Message)
		}
	})
}

func TestCrashedSyncFailedAtNextStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		crashed, err := harness.database.StartSync(t.Context(), "timer", base.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}

		harness.run(harness.worker)

		rows := harness.syncRows()
		if len(rows) != 2 || rows[1].ID != crashed || rows[0].Outcome != "done" {
			t.Fatalf("syncs = %+v, want the crashed one, then a done sync", rows)
		}
		recorded := harness.wantFailedWith(rows[1], "interrupted")
		if recorded.Message != "server crashed during sync" || !rows[1].EndedAt.Equal(base) {
			t.Errorf("crashed sync = %+v, error %+v", rows[1], recorded)
		}
		if got := harness.durationOf(crashed); got.Valid {
			t.Errorf("crashed sync duration_ms = %+v, want NULL (unknown)", got)
		}
		if got := harness.durationOf(rows[0].ID); !got.Valid {
			t.Error("done sync has no duration, want one")
		}
	})
}

func TestCrashedSyncClosedWithoutGarminKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		crashed, err := harness.database.StartSync(t.Context(), "timer", base.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		worker := garminsync.New(harness.database, nil, harness.counter, time.UTC, slog.New(slog.NewTextHandler(harness.logs, nil)), harness.now)

		harness.run(worker)

		rows := harness.syncRows()
		if len(rows) != 1 || rows[0].ID != crashed || rows[0].EndedAt.IsZero() {
			t.Fatalf("syncs = %+v, want the crashed one closed", rows)
		}
		harness.wantFailedWith(rows[0], "interrupted")
		if got := harness.durationOf(crashed); got.Valid {
			t.Errorf("duration_ms = %+v, want NULL", got)
		}
	})
}

func TestFetchAnotherYearTrigger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)

		harness.fetchAnotherYearLater()

		if row := harness.lastSync(); row.Trigger != "fetch_year" || row.Outcome != "done" {
			t.Errorf("sync = %+v, want a done fetch_year sync", row)
		}
		harness.wantBackfillFrom(monthsAgo(24))
	})
}

func TestShutdownAfterLastPhaseKeepsCompletedSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.addHealthDays(day(-1))
		ctx, cancel := context.WithCancel(t.Context())

		harness.worker.SyncCancelledAtEnd(ctx, cancel)

		row := harness.lastSync()
		if row.Outcome != "done" || row.ErrorID != 0 {
			t.Errorf("sync = %+v, want done without an error", row)
		}
		if errors := harness.syncErrors(); len(errors) != 0 {
			t.Errorf("sync errors = %+v, want none", errors)
		}
		if got := harness.progress().LastSyncEnd; got.IsZero() {
			t.Error("LastSyncEnd not saved for the completed sync")
		}
		harness.wantState("up_to_date")
	})
}

func TestFailedStartKeepsPreviousState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)
		harness.wantState("up_to_date")

		harness.failSyncStarts(true)
		harness.syncAgain()

		harness.wantState("up_to_date")
	})
}
