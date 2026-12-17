package garminsync_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
)

func TestThrottleIsShownAndLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-1))
		throttleOnce(harness, mDailies)

		harness.run(harness.worker)

		harness.wantState("throttled")
		if got, want := harness.worker.Status(t.Context()).RetryAt, base.Add(5*time.Minute); !got.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", got, want)
		}
		recorded := harness.syncErrors()
		if len(recorded) != 1 {
			t.Fatalf("errors = %+v, want one throttle", recorded)
		}
		// 13 activity chunks, then the throttled daily summaries request.
		want := errorDetail{Phase: "health", Item: "daily:" + day(-365), RequestsSoFar: 14}
		if got := detailOf(t, recorded[0]); got != want || !recorded[0].At.Equal(base) {
			t.Errorf("error = %+v, detail %+v; want detail %+v at %v", recorded[0], got, want, base)
		}
		if !strings.Contains(harness.logs.String(), "level=WARN") {
			t.Errorf("no warning logged: %s", harness.logs.String())
		}
	})
}

func TestThrottleWaitsFiveMinutesThenResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-1))
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)

		advance(5*time.Minute - time.Second)
		harness.wantState("throttled")
		advance(time.Second)

		harness.wantState("up_to_date")
		if got := harness.worker.Status(t.Context()).RetryAt; !got.IsZero() {
			t.Errorf("RetryAt = %v after resuming, want zero", got)
		}
		if got := harness.healthCounts()[health.TypeDaily]; got != 1 {
			t.Errorf("daily days = %d, want 1", got)
		}
		if count := len(harness.fake.callsTo(mActivities)); count != 13 {
			t.Errorf("activity requests = %d, want 13 (resumed, not restarted)", count)
		}
	})
}

func TestShutdownDuringThrottleWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		throttleOnce(harness, mActivities)
		stop := harness.run(harness.worker)
		harness.wantState("throttled")

		returned := make(chan struct{})
		go func() {
			stop()
			close(returned)
		}()
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatal("Run did not return while waiting out a throttle")
		}
	})
}

func TestKeyRejectedStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.setHook(func(context.Context, call) error {
			return fmt.Errorf("garmin: obtaining access token: %w", auth.ErrInvalidKey)
		})

		harness.run(harness.worker)
		harness.wantState("key_rejected")
		harness.worker.Sync(garminsync.TriggerRefresh)
		advance(time.Hour)

		if count := harness.fake.totalCalls(); count != 1 {
			t.Errorf("Garmin calls = %d, want 1", count)
		}
		harness.wantState("key_rejected")
		if rows := harness.syncRows(); len(rows) != 1 {
			t.Fatalf("syncs = %+v, want only the first", rows)
		}
		recorded := harness.wantFailedWith(harness.lastSync(), "key_rejected")
		if detail := detailOf(t, recorded); detail.Phase != "activities" || detail.Attempt != 0 {
			t.Errorf("detail = %+v, want the activities phase and no attempt counted", detail)
		}
	})
}

func TestKeyRejectionBeatsStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.setHook(func(context.Context, call) error {
			return fmt.Errorf("garmin: obtaining access token: %w", auth.ErrInvalidKey)
		})

		harness.worker.SyncStoppedAtEnd(t.Context()) // Stop lands after the rejection, before the row closes

		harness.wantState("key_rejected")
		harness.wantFailedWith(harness.lastSync(), "key_rejected")
	})
}

func TestUnavailableIsACopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mSleep || call.Method == mDailies {
				return garminconnect.ErrForbidden
			}
			return nil
		})
		harness.run(harness.worker)

		got := harness.worker.Status(t.Context()).Unavailable
		if !slices.Equal(got, []string{health.TypeDaily, health.TypeSleep}) {
			t.Fatalf("Unavailable = %v, want [daily sleep]", got)
		}
		got[0] = "changed"
		if again := harness.worker.Status(t.Context()).Unavailable; again[0] != health.TypeDaily {
			t.Errorf("Status shares its Unavailable slice: %v", again)
		}
	})
}

func TestFetchAnotherYearIgnoredWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: monthsAgo(30)})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: monthsAgo(18)})
		harness.run(harness.worker)
		// The extension stops at a failing chunk of the added year.
		failChunk(harness, mActivities, day(-731))
		harness.fetchAnotherYearLater()
		harness.fake.setHook(nil)

		// Pressed again while the first extension is unfinished: ignored.
		harness.fetchAnotherYearLater()

		harness.wantBackfillFrom(monthsAgo(24))

		// The next sync finishes the extension.
		harness.syncAgain()
		if got := harness.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored = %v, want [2]", got)
		}
		harness.wantState("up_to_date")

		// Once the extension is done, another year can be fetched.
		harness.fetchAnotherYearLater()
		harness.wantBackfillFrom(monthsAgo(36))
		if got := harness.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored = %v, want [1 2]", got)
		}
	})
}

func TestFetchAnotherYearTwiceInQuickSuccession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)
		advance(time.Hour)

		harness.worker.FetchAnotherYear()
		harness.worker.FetchAnotherYear()
		synctest.Wait()

		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (one year)", got, monthsAgo(24))
		}
	})
}

func TestFetchAnotherYearIgnoredAfterRestartWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		progress := syncedProgress(time.Hour)
		progress.BackfillFrom = monthsAgo(24)
		progress.ActivitiesExtendTo, progress.ActivitiesResumeAt = day(-366), day(0)
		harness.setProgress(progress)
		harness.worker.FetchAnotherYear() // queued before Run starts

		harness.run(harness.worker)

		harness.wantBackfillFrom(monthsAgo(24))
		harness.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeBackfillDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(garminsync.Progress{BackfillFrom: monthsAgo(12)})
		// Ignored: extending a backfill not yet done could add a second year
		// on a repeated press, with no saved extension to tell.
		harness.worker.FetchAnotherYear()

		harness.run(harness.worker)

		harness.wantBackfillFrom(monthsAgo(12))
		harness.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeFirstCompleteSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		// Chunks done, but no complete sync yet (say a phase was blocked).
		harness.setProgress(garminsync.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: day(0)})
		harness.worker.FetchAnotherYear()

		harness.run(harness.worker)

		harness.wantBackfillFrom(monthsAgo(12))
	})
}

func TestRefusedHealthTypesShownAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.fake.addHealthDays(day(-20))
		if err := garminsync.SetRefusedFrom(t.Context(), harness.database, health.TypeHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mHRV {
				<-release
				return garminconnect.ErrForbidden
			}
			return nil
		})

		harness.run(harness.worker)
		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{health.TypeHRV}) {
			t.Errorf("Unavailable during the first sync = %v, want [hrv]", got)
		}
		close(release)
		synctest.Wait()

		// Asked once per restart: one request, then none until the next restart.
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests in the first sync = %d, want 1", count)
		}
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests after the next sync = %d, want still 1", count)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{health.TypeHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

func TestRefusedHealthTypesUnreadableAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		if err := harness.database.Close(); err != nil {
			t.Fatal(err)
		}
		harness.run(harness.worker)
		if !strings.Contains(harness.logs.String(), "refused") {
			t.Errorf("failure to read refused types not logged: %s", harness.logs.String())
		}
	})
}

func TestFailedExtensionIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		good := syncedProgress(time.Hour)
		harness.setProgress(good)
		harness.worker.FetchAnotherYear() // accepted; applied when the sync starts
		bad := good
		bad.BackfillFrom = "bad"
		harness.setProgress(bad)

		harness.run(harness.worker)
		harness.wantState("idle")

		harness.setProgress(good)
		harness.syncAgain()

		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (the extension retried)", got, monthsAgo(24))
		}
	})
}

func TestFailedStartKeepsItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		good := syncedProgress(time.Hour)
		harness.setProgress(good)
		// HRV was refused before the restart: the first sync asks again.
		if err := garminsync.SetRefusedFrom(t.Context(), harness.database, health.TypeHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		harness.worker.FetchAnotherYear()
		bad := good
		bad.BackfillFrom = "bad"
		harness.setProgress(bad)

		harness.run(harness.worker)
		advance(time.Hour)
		if rows := harness.syncRows(); len(rows) != 1 {
			t.Fatalf("syncs = %+v, want one: a failed start is not retried on its own", rows)
		}
		harness.wantFailedWith(harness.lastSync(), "store")

		harness.setProgress(good)
		harness.syncAgain()
		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (the extension kept for the next sync)", got, monthsAgo(24))
		}
		if len(harness.fake.callsTo(mHRV)) == 0 {
			t.Error("HRV not asked again after the failed start")
		}
		if row := harness.lastSync(); row.Trigger != "fetch_year" {
			t.Errorf("sync that saved the extension = %+v, want trigger fetch_year", row)
		}
	})
}

func TestUnrecordedSyncKeepsItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		// HRV was refused before the restart: the first sync asks again.
		if err := garminsync.SetRefusedFrom(t.Context(), harness.database, health.TypeHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		harness.failSyncStarts(true)
		harness.run(harness.worker)
		if count := harness.fake.totalCalls(); count != 0 {
			t.Fatalf("Garmin requests = %d, want 0 while the sync can't be recorded", count)
		}

		harness.failSyncStarts(false)
		harness.syncAgain()
		if len(harness.fake.callsTo(mHRV)) == 0 {
			t.Error("HRV not asked again after the unrecorded sync")
		}
		if rows := harness.syncRows(); len(rows) != 1 || rows[0].Outcome != "done" {
			t.Errorf("syncs = %+v, want one done", rows)
		}
	})
}

func TestNoErrorLoggedWhenStoppedBeforeSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		harness.worker.Run(ctx)

		if strings.Contains(harness.logs.String(), "level=ERROR") {
			t.Errorf("errors logged for a server stopped before its sync: %s", harness.logs.String())
		}
		if rows := harness.syncRows(); len(rows) != 0 {
			t.Errorf("syncs = %+v, want none", rows)
		}
	})
}

func TestNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		worker := garminsync.New(harness.database, nil, time.UTC, slog.New(slog.DiscardHandler), harness.now)
		if got := worker.Status(t.Context()).State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}

		stop := harness.run(worker)
		worker.Sync(garminsync.TriggerAppOpen)
		worker.FetchAnotherYear()
		worker.Stop()
		synctest.Wait()
		if got := worker.Status(t.Context()).State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}
		if progress := harness.progress(); progress != (garminsync.Progress{}) {
			t.Errorf("progress = %+v, want none", progress)
		}
		stop()
	})
}

// storeFailure is a store write that fails because the store is closed as
// a Garmin request starts.
type storeFailure struct {
	name   string
	setup  func(harness *harness)
	method string // the store is closed as this Garmin request starts
	err    error  // what that request returns
}

var storeFailures = []storeFailure{
	{"recording a failure", nil, mActivities, garminconnect.ErrServer},
	{"logging a throttle", nil, mActivities, garminconnect.ErrRateLimited},
	{
		"storing an activity",
		func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour)) // one chunk, holding the activity
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-1)})
		},
		mActivities,
		nil,
	},
	{"deleting missing activities", nil, mActivities, nil},
	{
		"storing a health day",
		func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour)) // one chunk, holding the day
			harness.fake.addHealthDays(day(-1))
		},
		mDailies,
		nil,
	},
	{"clearing a health failure", nil, mDailies, nil},
	{"saving progress", nil, mVO2Max, garminconnect.ErrForbidden},
	{
		"storing splits",
		func(harness *harness) {
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		},
		mSeries,
		nil,
	},
	{
		"storing a refused type's history",
		func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour))
			harness.fake.addHealthDays(day(-20))
			if err := garminsync.SetRefusedFrom(harness.t.Context(), harness.database, health.TypeHRV, day(-30)); err != nil {
				harness.t.Fatal(err)
			}
		},
		mHRV,
		nil,
	},
	{"forgetting a refused type's failures", nil, mHRV, garminconnect.ErrForbidden},
	{
		"marking no splits",
		func(harness *harness) {
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})
		},
		mSeries,
		nil,
	},
}

// closeStoreAt closes harness's store as the first request to method starts,
// which then returns err.
func closeStoreAt(harness *harness, method string, err error) {
	closed := false
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method != method || closed {
			return nil
		}
		closed = true
		// Closing the store makes the worker's next write fail.
		return errors.Join(err, harness.database.Close())
	})
}

func TestStoreFailureEndsSync(t *testing.T) {
	for _, test := range storeFailures {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t)
				if test.setup != nil {
					test.setup(harness)
				}
				closeStoreAt(harness, test.method, test.err)

				harness.run(harness.worker)

				harness.wantState("idle")
				if !strings.Contains(harness.logs.String(), "level=ERROR") {
					t.Errorf("store failure not logged as an error: %s", harness.logs.String())
				}
			})
		})
	}
}

func TestStoreUnreadableAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		if err := harness.database.Close(); err != nil {
			t.Fatal(err)
		}

		harness.run(harness.worker)
		harness.wantState("idle")
		if count := harness.fake.totalCalls(); count != 0 {
			t.Errorf("Garmin requests = %d, want 0", count)
		}

		harness.worker.FetchAnotherYear() // can't read the progress: ignored
		synctest.Wait()
		if !strings.Contains(harness.logs.String(), "read progress") {
			t.Errorf("FetchAnotherYear failure not logged: %s", harness.logs.String())
		}

		// A sync can't be recorded either, so it doesn't ask Garmin.
		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerRefresh)
		synctest.Wait()
		if count := harness.fake.totalCalls(); count != 0 {
			t.Errorf("Garmin requests after Sync = %d, want 0", count)
		}
		if !strings.Contains(harness.logs.String(), "record sync start") {
			t.Errorf("unrecorded sync not logged: %s", harness.logs.String())
		}
	})
}

func TestTriggerDuringSyncIsSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mActivities {
				<-release
			}
			return nil
		})

		harness.run(harness.worker)
		harness.wantState("syncing")
		harness.worker.Sync(garminsync.TriggerAppOpen)
		harness.worker.Sync(garminsync.TriggerTimer)
		close(release)
		synctest.Wait()

		if rows := harness.syncRows(); len(rows) != 1 {
			t.Errorf("syncs = %+v, want only the running one", rows)
		}
		if count := len(harness.fake.callsTo(mActivities)); count != 1 {
			t.Errorf("activity requests = %d, want 1 (no queued sync)", count)
		}
	})
}

func TestTriggerWhileThrottledIsSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)
		harness.wantState("throttled")

		harness.worker.Sync(garminsync.TriggerAppOpen)
		advance(5 * time.Minute)

		harness.wantState("up_to_date")
		if rows := harness.syncRows(); len(rows) != 1 || rows[0].Outcome != "done" {
			t.Errorf("syncs = %+v, want only the throttled one, done", rows)
		}
		if count := len(harness.fake.callsTo(mActivities)); count != 1 {
			t.Errorf("activity requests = %d, want 1 (no extra sync)", count)
		}
	})
}

func TestEverySyncRetriesFailedItems(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(harness, &failing)
		harness.run(harness.worker)

		failing = false
		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		if count := len(harness.fake.callsTo(mSeries)); count != 2 {
			t.Errorf("series requests = %d, want 2", count)
		}
		if len(harness.splits(7)) != 1 {
			t.Error("splits not stored on the retry")
		}
		if row := harness.lastSync(); row.Trigger != "timer" || row.Outcome != "done" || row.Splits != 1 {
			t.Errorf("sync = %+v, want a done timer sync that saved the splits", row)
		}
	})
}

func TestStopEndsSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		holdActivitiesFrom(harness, day(-308)) // the third chunk
		harness.run(harness.worker)
		harness.wantState("syncing")

		harness.worker.Stop()
		synctest.Wait()

		row := harness.lastSync()
		if row.Outcome != "stopped_by_user" || row.ErrorID != 0 || row.EndedAt.IsZero() {
			t.Errorf("sync = %+v, want stopped_by_user without an error", row)
		}
		harness.wantState("idle")
		harness.fake.setHook(nil)
		harness.fake.resetCalls()
		harness.syncAgain()
		if calls := harness.fake.callsTo(mActivities); len(calls) == 0 || calls[0].From != day(-308) {
			t.Errorf("activity requests = %+v, want resumed from %s", calls, day(-308))
		}
		if row := harness.lastSync(); row.Outcome != "done" {
			t.Errorf("sync after the stop = %+v, want done", row)
		}
	})
}

func TestStopWhileThrottled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)
		harness.wantState("throttled")

		harness.worker.Stop()
		synctest.Wait()

		if row := harness.lastSync(); row.Outcome != "stopped_by_user" || !row.EndedAt.Equal(base) {
			t.Errorf("sync = %+v, want stopped_by_user at once", row)
		}
		harness.wantState("throttled") // the throttle outlives the stop
		if got := harness.progress().ActivitiesDoneTo; got != day(0) {
			t.Errorf("ActivitiesDoneTo = %s, want %s (progress kept)", got, day(0))
		}
		harness.worker.Stop() // nothing running: no effect
	})
}

func TestStopDuringThrottleKeepsThrottleUntilRetryTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)
		harness.wantState("throttled")
		retryAt := base.Add(5 * time.Minute)

		harness.worker.Stop()
		synctest.Wait()

		if row := harness.lastSync(); row.Outcome != "stopped_by_user" {
			t.Errorf("sync = %+v, want stopped_by_user", row)
		}
		harness.wantState("throttled")
		if got := harness.worker.Status(t.Context()).RetryAt; !got.Equal(retryAt) {
			t.Errorf("RetryAt = %v, want %v", got, retryAt)
		}
		harness.fake.resetCalls()
		rows := len(harness.syncRows())
		advance(time.Minute)
		harness.worker.Sync(garminsync.TriggerRefresh)
		synctest.Wait()
		if calls := harness.fake.callsTo(mActivities); len(calls) != 0 {
			t.Errorf("activity requests = %+v, want none before retryAt", calls)
		}
		if got := len(harness.syncRows()); got != rows {
			t.Errorf("syncs = %d, want %d (no new sync before retryAt)", got, rows)
		}

		advance(4 * time.Minute)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()
		if got := len(harness.syncRows()); got != rows+1 {
			t.Errorf("syncs = %d, want %d (a sync after retryAt)", got, rows+1)
		}
		harness.wantState("up_to_date")
	})
}

func TestSyncAskedBeforeStartIsAnsweredByIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.worker.Sync(garminsync.TriggerAppOpen)
		harness.worker.FetchAnotherYear() // a sync is already asked for: ignored

		harness.run(harness.worker)

		if rows := harness.syncRows(); len(rows) != 1 || rows[0].Trigger != "server_start" {
			t.Errorf("syncs = %+v, want only the server start's", rows)
		}
		harness.wantBackfillFrom(monthsAgo(12))
	})
}

func TestStatusReportsLastSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		if status := harness.worker.Status(t.Context()); status.LastSyncID != 0 || status.LastSyncDone {
			t.Errorf("before any sync: id %d done %v, want 0 false", status.LastSyncID, status.LastSyncDone)
		}

		harness.run(harness.worker)
		status := harness.worker.Status(t.Context())
		if last := harness.lastSync(); status.LastSyncID != last.ID || last.Outcome != "done" || !status.LastSyncDone {
			t.Errorf("after a complete sync: id %d done %v, want id %d done true", status.LastSyncID, status.LastSyncDone, last.ID)
		}
	})
}

func TestStatusReportsFailedLastSyncNotDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.setHook(func(context.Context, call) error {
			return fmt.Errorf("garmin: obtaining access token: %w", auth.ErrInvalidKey)
		})
		harness.run(harness.worker)

		status := harness.worker.Status(t.Context())
		if last := harness.lastSync(); status.LastSyncID != last.ID || status.LastSyncDone {
			t.Errorf("after a failed sync: id %d done %v, want id %d done false", status.LastSyncID, status.LastSyncDone, last.ID)
		}
	})
}
