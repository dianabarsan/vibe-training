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
	"github.com/dianabarsan/vibe-training/internal/store"
)

// throttleOnce makes the first call to method fail with ErrRateLimited.
func throttleOnce(harness *harness, method string) {
	throttled := false
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == method && !throttled {
			throttled = true
			return fmt.Errorf("garmin: daily summaries: %w", garminconnect.ErrRateLimited)
		}
		return nil
	})
}

func TestThrottleWaitsFiveMinutesThenResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-1))
		throttleOnce(harness, mDailies)

		harness.run(harness.worker)

		harness.wantState("throttled")
		if got, want := harness.worker.Status().RetryAt, base.Add(5*time.Minute); !got.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", got, want)
		}
		events := harness.events()
		if len(events) != 1 {
			t.Fatalf("events = %+v, want one throttle", events)
		}
		event := events[0]
		// 13 activity chunks, then the throttled daily summaries request.
		if event.Kind != "throttled" || event.Phase != "health" || event.RequestsSoFar != 14 || !event.At.Equal(base) {
			t.Errorf("event = %+v", event)
		}
		if !strings.Contains(harness.logs.String(), "level=WARN") {
			t.Errorf("no warning logged: %s", harness.logs.String())
		}

		advance(5*time.Minute - time.Second)
		harness.wantState("throttled")
		advance(time.Second)

		harness.wantState("up_to_date")
		if got := harness.worker.Status().RetryAt; !got.IsZero() {
			t.Errorf("RetryAt = %v after resuming, want zero", got)
		}
		if got := harness.healthCounts()[store.KindDaily]; got != 1 {
			t.Errorf("daily days = %d, want 1", got)
		}
		if count := len(harness.fake.callsTo(mActivities)); count != 13 {
			t.Errorf("activity requests = %d, want 13 (resumed, not restarted)", count)
		}
	})
}

func TestTriggerDuringThrottleWaitIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		throttleOnce(harness, mDailies)
		harness.run(harness.worker)

		harness.worker.Trigger()
		advance(5 * time.Minute)

		harness.wantState("up_to_date")
		if count := len(harness.fake.callsTo(mActivities)); count != 1 {
			t.Errorf("activity requests = %d, want 1 (no extra sync)", count)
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
		harness.worker.Trigger()
		harness.worker.Refresh()
		advance(time.Hour)

		if count := harness.fake.totalCalls(); count != 1 {
			t.Errorf("Garmin calls = %d, want 1", count)
		}
		harness.wantState("key_rejected")
		if len(harness.events()) != 0 {
			t.Errorf("a rejected key was logged as an item failure: %+v", harness.events())
		}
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

		got := harness.worker.Status().Unavailable
		if !slices.Equal(got, []string{store.KindDaily, store.KindSleep}) {
			t.Fatalf("Unavailable = %v, want [daily sleep]", got)
		}
		got[0] = "changed"
		if again := harness.worker.Status().Unavailable; again[0] != store.KindDaily {
			t.Errorf("Status shares its Unavailable slice: %v", again)
		}
	})
}

func TestRefreshRetriesSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(harness, &failing)
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		if count := harness.worker.Status().SkippedItems; count != 1 {
			t.Fatalf("SkippedItems = %d, want 1", count)
		}

		failing = false
		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()

		if count := len(harness.fake.callsTo(mSeries)); count != 4 {
			t.Errorf("series requests = %d, want 4", count)
		}
		if count := harness.worker.Status().SkippedItems; count != 0 {
			t.Errorf("SkippedItems = %d, want 0", count)
		}
	})
}

func TestTriggerWhileBusyIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mActivities && len(harness.fake.callsTo(mActivities)) == 1 {
				<-release
			}
			return nil
		})

		harness.run(harness.worker)
		harness.wantState("syncing")
		harness.worker.Trigger()
		harness.worker.Trigger()
		close(release)
		synctest.Wait()

		if count := len(harness.fake.callsTo(mActivities)); count != 2 {
			t.Errorf("syncs = %d, want 2 (the first and one extra)", count)
		}
	})
}

func TestTriggerIfStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.run(harness.worker)

		advance(15*time.Minute - time.Second)
		harness.worker.TriggerIfStale()
		synctest.Wait()
		if count := len(harness.fake.callsTo(mActivities)); count != 1 {
			t.Errorf("syncs within 15 minutes = %d, want 1", count)
		}

		advance(time.Second)
		harness.worker.TriggerIfStale()
		synctest.Wait()
		if count := len(harness.fake.callsTo(mActivities)); count != 2 {
			t.Errorf("syncs after 15 minutes = %d, want 2", count)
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
		advance(time.Hour)
		harness.worker.FetchAnotherYear()
		synctest.Wait()
		harness.fake.setHook(nil)

		// Pressed again while the first extension is unfinished: ignored.
		advance(time.Hour)
		harness.worker.FetchAnotherYear()
		synctest.Wait()

		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}

		// The next sync finishes the extension.
		harness.syncAgain()
		if got := harness.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored = %v, want [2]", got)
		}
		harness.wantState("up_to_date")

		// Once the extension is done, another year can be fetched.
		advance(time.Hour)
		harness.worker.FetchAnotherYear()
		synctest.Wait()
		if got := harness.progress().BackfillFrom; got != monthsAgo(36) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(36))
		}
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

		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}
		harness.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeBackfillDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(store.Progress{BackfillFrom: monthsAgo(12)})
		// Ignored: extending a backfill not yet done could add a second year
		// on a repeated press, with no saved extension to tell.
		harness.worker.FetchAnotherYear()

		harness.run(harness.worker)

		if got := harness.progress().BackfillFrom; got != monthsAgo(12) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(12))
		}
		harness.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeFirstCompleteSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		// Chunks done, but no complete sync yet (say a phase was blocked).
		harness.setProgress(store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: day(0)})
		harness.worker.FetchAnotherYear()

		harness.run(harness.worker)

		if got := harness.progress().BackfillFrom; got != monthsAgo(12) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(12))
		}
	})
}

func TestRefusedKindsShownAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.fake.addHealthDays(day(-20))
		if err := harness.db.SetRefusedFrom(t.Context(), store.KindHRV, day(-30)); err != nil {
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
		if got := harness.worker.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable during the first sync = %v, want [hrv]", got)
		}
		close(release)
		synctest.Wait()

		// Asked once per restart: one request, then none until Refresh.
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests in the first sync = %d, want 1", count)
		}
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests after the next sync = %d, want still 1", count)
		}
		if got := harness.worker.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

func TestRefusedKindsUnreadableAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		if err := harness.db.Close(); err != nil {
			t.Fatal(err)
		}
		harness.run(harness.worker)
		if !strings.Contains(harness.logs.String(), "refused") {
			t.Errorf("failure to read refused kinds not logged: %s", harness.logs.String())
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

// onLog is a log writer that calls the function with each line, as the worker logs it.
type onLog func(line string)

func (logLine onLog) Write(data []byte) (int, error) {
	logLine(string(data))
	return len(data), nil
}

func TestFailedStartRetriedOnceWithoutPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		good := syncedProgress(time.Hour)
		harness.setProgress(good)
		// HRV was refused before the restart: the first sync asks again.
		if err := harness.db.SetRefusedFrom(t.Context(), store.KindHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		bad := good
		bad.BackfillFrom = "bad"
		stops := 0
		// The store recovers as soon as the failed start is logged.
		recoverStore := onLog(func(line string) {
			if strings.Contains(line, "garmin sync: stopped") {
				stops++
				harness.setProgress(good)
			}
		})
		worker := garminsync.New(harness.db, harness.fake, harness.counter, time.UTC, slog.New(slog.NewTextHandler(recoverStore, nil)), harness.now)
		worker.FetchAnotherYear()
		harness.setProgress(bad)

		harness.run(worker)

		if stops != 1 {
			t.Errorf("failed starts = %d, want 1", stops)
		}
		if got := harness.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (the extension retried without a press)", got, monthsAgo(24))
		}
		if len(harness.fake.callsTo(mHRV)) == 0 {
			t.Error("HRV not asked again after the failed start")
		}
	})
}

func TestFailedStartDoesNotSpin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.worker.FetchAnotherYear()
		bad := syncedProgress(time.Hour)
		bad.BackfillFrom = "bad"
		harness.setProgress(bad)

		harness.run(harness.worker)
		advance(time.Hour)

		stops := func() int { return strings.Count(harness.logs.String(), "garmin sync: stopped") }
		if count := stops(); count != 2 {
			t.Errorf("failed starts = %d, want 2 (the sync and one retry)", count)
		}
		harness.wantState("idle")

		harness.worker.TriggerIfStale()
		synctest.Wait()
		advance(time.Hour)
		if count := stops(); count != 4 {
			t.Errorf("failed starts after a stale trigger = %d, want 4 (one more retry)", count)
		}
	})
}

func TestNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		worker := garminsync.New(harness.db, nil, harness.counter, time.UTC, slog.New(slog.DiscardHandler), harness.now)
		if got := worker.Status().State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}

		stop := harness.run(worker)
		worker.Trigger()
		worker.TriggerIfStale()
		worker.FetchAnotherYear()
		worker.Refresh()
		synctest.Wait()
		if got := worker.Status().State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}
		if progress := harness.progress(); progress != (store.Progress{}) {
			t.Errorf("progress = %+v, want none", progress)
		}
		stop()
	})
}

func TestStoreFailureEndsSync(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(setupHarness *harness)
		method string // the store is closed as this Garmin request starts
		err    error  // what that request returns
	}{
		{"recording a failure", nil, mActivities, garminconnect.ErrServer},
		{"logging a throttle", nil, mActivities, garminconnect.ErrRateLimited},
		{"storing an activity", func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour)) // one chunk, holding the activity
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-1)})
		}, mActivities, nil},
		{"deleting missing activities", nil, mActivities, nil},
		{"storing a health day", func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour)) // one chunk, holding the day
			harness.fake.addHealthDays(day(-1))
		}, mDailies, nil},
		{"clearing a health failure", nil, mDailies, nil},
		{"saving progress", nil, mVO2Max, garminconnect.ErrForbidden},
		{"storing splits", func(harness *harness) {
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		}, mSeries, nil},
		{"storing a refused kind's history", func(harness *harness) {
			harness.setProgress(syncedProgress(time.Hour))
			harness.fake.addHealthDays(day(-20))
			if err := harness.db.SetRefusedFrom(harness.t.Context(), store.KindHRV, day(-30)); err != nil {
				harness.t.Fatal(err)
			}
		}, mHRV, nil},
		{"forgetting a refused kind's failures", nil, mHRV, garminconnect.ErrForbidden},
		{"marking no splits", func(harness *harness) {
			harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})
		}, mSeries, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t)
				if test.setup != nil {
					test.setup(harness)
				}
				closed := false
				harness.fake.setHook(func(_ context.Context, call call) error {
					if call.Method != test.method || closed {
						return nil
					}
					closed = true
					// Closing the store makes the worker's next write fail.
					return errors.Join(test.err, harness.db.Close())
				})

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
		if err := harness.db.Close(); err != nil {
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

		// Refresh can't reset the skipped items either, so it doesn't sync.
		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()
		if count := harness.fake.totalCalls(); count != 0 {
			t.Errorf("Garmin requests after Refresh = %d, want 0", count)
		}
		if !strings.Contains(harness.logs.String(), "reset skipped items") {
			t.Errorf("Refresh failure not logged: %s", harness.logs.String())
		}
	})
}
