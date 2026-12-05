package garminsync_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// backfillAroundTwelveMonths stores activities and health days on both sides
// of the 12-month backfill start, then runs the first sync.
func backfillAroundTwelveMonths(harness *harness) {
	for index, chunkDay := range []string{monthsAgo(13), day(-367), day(-366), day(-200), day(0)} {
		harness.fake.addActivity(fakeActivity{ID: int64(index + 1), TypeKey: "strength_training", Day: chunkDay})
	}
	harness.fake.addHealthDays(monthsAgo(13), day(-367), day(-366), day(0))
	harness.run(harness.worker)
}

func TestBackfillStoresTwelveMonths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		backfillAroundTwelveMonths(harness)

		// 12 months back is day(-365); one extra day is fetched before it.
		if got, want := harness.activityDays(), []string{day(-366), day(-200), day(0)}; !slices.Equal(got, want) {
			t.Errorf("activity days = %v, want %v", got, want)
		}
		wantHealth := map[string]int{store.KindDaily: 2, store.KindSleep: 2, store.KindHRV: 2, store.KindVO2Max: 2}
		if got := harness.healthCounts(); fmt.Sprint(got) != fmt.Sprint(wantHealth) {
			t.Errorf("health counts = %v, want %v", got, wantHealth)
		}
		harness.wantState("up_to_date")
		progress := harness.progress()
		if progress.BackfillFrom != day(-365) || progress.ActivitiesDoneTo != day(0) || progress.HealthDoneTo != day(0) {
			t.Errorf("progress = %+v", progress)
		}
		if !progress.LastSyncAt.Equal(base) || !harness.worker.Status().LastSyncAt.Equal(base) {
			t.Errorf("LastSyncAt = %v (status %v), want %v", progress.LastSyncAt, harness.worker.Status().LastSyncAt, base)
		}
	})
}

func TestBackfillRequestsThirtyDayChunks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		backfillAroundTwelveMonths(harness)

		activityCalls := harness.fake.callsTo(mActivities)
		if len(activityCalls) != 13 {
			t.Errorf("activity requests = %d, want 13 chunks of at most 30 days", len(activityCalls))
		}
		if got, want := activityCalls[0].From, day(-366); got != want {
			t.Errorf("first request from %s, want %s", got, want)
		}
		if got, want := activityCalls[len(activityCalls)-1].To, day(1); got != want {
			t.Errorf("last request to %s, want %s", got, want)
		}
		for _, method := range []string{mDailies, mSleep, mHRV, mVO2Max} {
			if count := len(harness.fake.callsTo(method)); count != 13 {
				t.Errorf("%s requests = %d, want 13", method, count)
			}
		}
	})
}

// runUntilThirdActivityChunk runs the worker until it starts the third chunk
// of activities, as if the app were stopped then, and returns the activity
// requests made.
func runUntilThirdActivityChunk(harness *harness) []call {
	ctx, cancel := context.WithCancel(harness.t.Context())
	harness.fake.setHook(func(ctx context.Context, call call) error {
		if call.Method == mActivities && len(harness.fake.callsTo(mActivities)) == 3 {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	harness.worker.Run(ctx)
	return harness.fake.callsTo(mActivities)
}

func TestBackfillResumesAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		for index, chunkDay := range []string{day(-360), day(-320), day(-280), day(-10)} {
			harness.fake.addActivity(fakeActivity{ID: int64(index + 1), TypeKey: "strength_training", Day: chunkDay})
		}
		firstRun := runUntilThirdActivityChunk(harness)
		if got := harness.progress().ActivitiesDoneTo; got != day(-308) {
			t.Fatalf("ActivitiesDoneTo after stop = %s, want %s (end of chunk 2)", got, day(-308))
		}
		if len(harness.events()) != 0 {
			t.Errorf("a shutdown was logged as a failure: %+v", harness.events())
		}

		harness.restart()

		resumed := harness.fake.callsTo(mActivities)
		if got, want := resumed[0].From, day(-308); got != want {
			t.Errorf("resumed from %s, want %s (chunk 3 with its extra day)", got, want)
		}
		for _, call := range resumed {
			if call.From < firstRun[2].From {
				t.Errorf("chunk fetched again after restart: %+v", call)
			}
		}
		if got, want := harness.activityIDs(), []int64{1, 2, 3, 4}; !slices.Equal(got, want) {
			t.Errorf("stored activities = %v, want %v", got, want)
		}
		harness.wantState("up_to_date")
	})
}

func TestDeletedInGarminRemovedWithinWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-30), DistanceM: 1000})
		harness.run(harness.worker)
		if len(harness.splits(1)) == 0 {
			t.Fatal("run 1 has no splits before the delete")
		}

		harness.fake.removeActivity(1)
		harness.fake.removeActivity(2)
		advance(time.Hour)
		harness.worker.Trigger()
		synctest.Wait()

		if got := harness.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored activities = %v, want [2] (1 deleted, 2 outside the window)", got)
		}
		if splits := harness.splits(1); len(splits) != 0 {
			t.Errorf("deleted run keeps splits %+v", splits)
		}
		done, total, err := harness.db.SplitCounts(t.Context())
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
	})
}

// failRunSplitsThreeSyncs stores run 7 and fails its splits on three syncs
// while *failing is true.
func failRunSplitsThreeSyncs(harness *harness, failing *bool) {
	harness.fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
	failSeries(harness, failing)
	harness.run(harness.worker)
	harness.syncAgain()
	harness.syncAgain()
}

func TestFailedItemNotSkippedAfterOneAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(harness, &failing)
		harness.run(harness.worker)
		harness.wantState("up_to_date")
		harness.wantSkipped(0)
	})
}

func TestFailedItemSkippedAfterThreeAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failing := true
		failRunSplitsThreeSyncs(harness, &failing)

		events := harness.events()
		if len(events) != 3 {
			t.Fatalf("events = %+v, want 3 failures", events)
		}
		for index, event := range events {
			wantAttempt := 3 - index // newest first
			if event.Kind != "failed" || event.Phase != "splits" || event.Item != store.SplitsItem(7) ||
				event.Attempt != wantAttempt || !strings.Contains(event.Reason, "server error") {
				t.Errorf("event %d = %+v", index, event)
			}
		}
		harness.wantSkipped(1)
		harness.wantState("up_to_date")
		if !strings.Contains(harness.logs.String(), "level=WARN") {
			t.Error("no warning logged for the failures")
		}
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mSeries)); count != 3 {
			t.Errorf("series requests = %d, want 3 (skipped on the 4th sync)", count)
		}
	})
}

func TestSkippedItemRetriedAfterResetSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failing := true
		failRunSplitsThreeSyncs(harness, &failing)

		failing = false
		if err := harness.db.ResetSkipped(t.Context()); err != nil {
			t.Fatal(err)
		}
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mSeries)); count != 4 {
			t.Errorf("series requests = %d, want 4 (retried after ResetSkipped)", count)
		}
		if len(harness.splits(7)) != 1 {
			t.Error("splits not stored after the retry")
		}
		harness.wantSkipped(0)
	})
}

func TestFailedChunkRetriedThenSkipped(t *testing.T) {
	tests := []struct {
		name   string
		method string
		item   string
	}{
		{"activities", mActivities, "activities:" + day(-336)},
		{"health", mSleep, "sleep:" + day(-336)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkChunkRetriedThenSkipped(t, test.method, test.item)
			})
		})
	}
}

// checkChunkRetriedThenSkipped fails the second backfill chunk of method,
// item, on every sync: it blocks its phase twice, then is skipped.
func checkChunkRetriedThenSkipped(t *testing.T, method, item string) {
	t.Helper()
	harness := newHarness(t)
	harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
	// The second chunk starts at day(-336) and is fetched from a day earlier.
	failChunk(harness, method, day(-337))

	harness.run(harness.worker)
	// The backfill stops at the failed chunk; the other phases go on.
	harness.wantState("idle")
	if !harness.progress().LastSyncAt.IsZero() {
		t.Error("LastSyncAt set by an incomplete sync")
	}
	if got := harness.activityIDs(); method == mActivities && len(got) != 0 {
		t.Errorf("activities after the failed chunk were stored: %v", got)
	}
	harness.syncAgain()
	harness.wantState("idle")
	harness.syncAgain()

	events := harness.events()
	if len(events) != 3 || events[0].Item != item || events[0].Attempt != 3 {
		t.Fatalf("events = %+v, want 3 failures of %s", events, item)
	}
	harness.wantState("up_to_date")
	harness.wantSkipped(1)
	if len(harness.splits(1)) != 1 {
		t.Error("the run after the skipped chunk has no splits")
	}
}

// skipChunk fails the backfill chunk of method fetched from day(-337) until
// it is skipped, then lets requests succeed and forgets the calls so far.
func skipChunk(harness *harness, method string) {
	failChunk(harness, method, day(-337))
	harness.run(harness.worker)
	harness.syncAgain()
	harness.syncAgain()
	harness.fake.setHook(nil)
	harness.fake.resetCalls()
}

// requestsBesidesWindow returns the requests to method other than the sync
// window's.
func requestsBesidesWindow(fake *fakeGarmin, method string) []call {
	var others []call
	for _, call := range fake.callsTo(method) {
		if call.From != day(-3) {
			others = append(others, call)
		}
	}
	return others
}

func TestSkippedChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-330)})
		// The second chunk, day(-336) to day(-308), is fetched from a day earlier.
		skipChunk(harness, mActivities)
		if count := harness.worker.Status().SkippedItems; count != 1 {
			t.Fatalf("SkippedItems = %d, want 1", count)
		}

		harness.refreshLater()

		if retries := requestsBesidesWindow(harness.fake, mActivities); len(retries) != 1 || retries[0].From != day(-337) {
			t.Errorf("activity requests besides the window = %+v, want one for the skipped chunk", retries)
		}
		if got := harness.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored activities = %v, want [1]", got)
		}
		harness.wantSkipped(0)
		harness.wantState("up_to_date")
	})
}

func TestSkippedChunkRetriedOnlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-330)})
		skipChunk(harness, mActivities)
		harness.refreshLater()

		// Retried once is enough: the next sync fetches only its window.
		harness.fake.resetCalls()
		harness.syncAgain()
		if calls := harness.fake.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests on the next sync = %+v, want only the window", calls)
		}
	})
}

func TestSkippedHealthChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-330))
		failChunk(harness, mSleep, day(-337))
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		harness.fake.setHook(nil)
		harness.fake.resetCalls()

		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()

		if calls := harness.fake.callsTo(mSleep); len(calls) != 2 || calls[0].From != day(-337) && calls[1].From != day(-337) {
			t.Errorf("sleep requests = %+v, want the window and the skipped chunk", calls)
		}
		if calls := harness.fake.callsTo(mDailies); len(calls) != 1 {
			t.Errorf("daily requests = %+v, want only the window (the other kinds weren't skipped)", calls)
		}
		if got := harness.healthCounts()[store.KindSleep]; got != 1 {
			t.Errorf("sleep days = %d, want 1", got)
		}
		if count := harness.worker.Status().SkippedItems; count != 0 {
			t.Errorf("SkippedItems = %d, want 0", count)
		}
	})
}

func TestRetryOfSkippedChunkFailsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failChunk(harness, mActivities, day(-337))
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		harness.fake.resetCalls()

		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()

		if count := len(harness.fake.callsTo(mActivities)); count != 2 {
			t.Errorf("activity requests = %d, want 2 (window and one retry)", count)
		}
		if count := harness.worker.Status().SkippedItems; count != 1 {
			t.Errorf("SkippedItems = %d, want 1 (skipped again)", count)
		}
		harness.wantState("up_to_date")
	})
}

// wantOnlyNewYear checks that the range requests since the last resetCalls
// asked only for the added year (base-730 to base-366) and the sync window.
func wantOnlyNewYear(t *testing.T, fake *fakeGarmin) {
	t.Helper()
	for _, method := range rangeMethods {
		covered := map[string]bool{}
		for _, call := range fake.callsTo(method) {
			switch {
			case call.From == day(-3) && call.To == day(1): // the sync window
			case call.From >= day(-731) && call.To <= day(-365):
				covered[call.From] = true
			default:
				t.Errorf("%s request %s to %s is outside the added year", method, call.From, call.To)
			}
		}
		if !covered[day(-731)] {
			t.Errorf("%s: the added year's first chunk wasn't requested", method)
		}
	}
}

// extendRunsByAYear stores a run 18 months back and one yesterday, with health
// days on both, syncs, then fetches another year.
func extendRunsByAYear(t *testing.T, harness *harness) {
	t.Helper()
	harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(18), DistanceM: 1000})
	harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
	harness.fake.addHealthDays(monthsAgo(18), day(-1))
	harness.run(harness.worker)
	if got := harness.activityIDs(); !slices.Equal(got, []int64{2}) {
		t.Fatalf("stored before = %v, want [2]", got)
	}
	harness.fake.resetCalls()
	harness.fetchAnotherYearLater()
}

func TestFetchAnotherYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		extendRunsByAYear(t, harness)

		harness.wantBackfillFrom(monthsAgo(24))
		if got := harness.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored after = %v, want [1 2]", got)
		}
		if got := harness.healthCounts()[store.KindDaily]; got != 2 {
			t.Errorf("daily days = %d, want 2", got)
		}
		wantOnlyNewYear(t, harness.fake)
		if calls := harness.fake.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the older run", calls)
		}
		progress := harness.progress()
		if progress.ActivitiesExtendTo != "" || progress.ActivitiesResumeAt != "" || progress.HealthExtendTo != "" || progress.HealthResumeAt != "" {
			t.Errorf("extension still pending: %+v", progress)
		}
		harness.wantState("up_to_date")
	})
}

func TestSyncAfterFetchAnotherYearFetchesWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		extendRunsByAYear(t, harness)

		harness.fake.resetCalls()
		harness.syncAgain()
		if calls := harness.fake.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests after extending = %+v, want only the window", calls)
		}
	})
}

// stopDuringAddedYear fetches another year and stops the worker (started by
// harness.run, stopped by stop) as the third chunk of the added year's
// activities starts. It returns the activity requests made.
func stopDuringAddedYear(harness *harness, stop func()) []call {
	harness.fake.resetCalls()
	harness.fake.setHook(func(ctx context.Context, call call) error {
		if call.Method == mActivities && call.From < day(-365) && len(harness.fake.callsTo(mActivities)) == 3 {
			go stop()
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	harness.fetchAnotherYearLater()
	return harness.fake.callsTo(mActivities)
}

// wantFetchedOnce checks that no activity chunk was requested twice, except
// the interrupted one.
func wantFetchedOnce(t *testing.T, fake *fakeGarmin, interrupted string) {
	t.Helper()
	seen := map[string]int{}
	for _, call := range fake.callsTo(mActivities) {
		seen[call.From]++
	}
	for from, count := range seen {
		if count > 1 && from != interrupted {
			t.Errorf("activities from %s requested %d times", from, count)
		}
	}
}

func TestFetchAnotherYearResumesAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: monthsAgo(20)})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: monthsAgo(14)})
		harness.fake.addHealthDays(monthsAgo(20), monthsAgo(14))
		firstRun := stopDuringAddedYear(harness, harness.run(harness.worker))
		if len(firstRun) != 3 {
			t.Fatalf("activity requests before the stop = %+v, want 3", firstRun)
		}

		harness.fake.setHook(nil)
		harness.worker = harness.newWorker()
		harness.run(harness.worker)

		wantOnlyNewYear(t, harness.fake)
		wantFetchedOnce(t, harness.fake, firstRun[2].From)
		if got := harness.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored = %v, want [1 2]", got)
		}
		if got := harness.healthCounts()[store.KindSleep]; got != 2 {
			t.Errorf("sleep days = %d, want 2", got)
		}
		harness.wantState("up_to_date")
	})
}

func TestThrottleMidHealthChunkSkipsDoneKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.fake.addHealthDays(day(-1))
		throttled := false
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mHRV && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})

		harness.run(harness.worker)
		advance(5 * time.Minute)

		for method, want := range map[string]int{mDailies: 1, mSleep: 1, mHRV: 2, mVO2Max: 1} {
			if count := len(harness.fake.callsTo(method)); count != want {
				t.Errorf("%s requests = %d, want %d", method, count, want)
			}
		}
		harness.wantState("up_to_date")
	})
}

func TestEveryRetryableChunkRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-300)})
		// Two failed chunks the mark has passed; the earlier one fails again.
		for _, item := range []string{"activities:" + day(-337), "activities:" + day(-308)} {
			if _, err := harness.db.RecordFailure(t.Context(), item, "HTTP 500"); err != nil {
				t.Fatal(err)
			}
		}
		failChunk(harness, mActivities, day(-338))

		harness.run(harness.worker)

		retried := map[string]bool{}
		for _, call := range harness.fake.callsTo(mActivities) {
			retried[call.From] = true
		}
		if !retried[day(-338)] || !retried[day(-309)] {
			t.Errorf("activity requests = %+v, want both failed chunks retried", harness.fake.callsTo(mActivities))
		}
		if got := harness.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored = %v, want [1]", got)
		}
	})
}

func TestStatusShowsLastSyncEndAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		progress := syncedProgress(2 * time.Hour)
		progress.LastSyncEnd = base.Add(-time.Hour)
		harness.setProgress(progress)
		harness.fake.setHook(func(ctx context.Context, _ call) error {
			<-ctx.Done() // hold the first request, so Status is read mid-sync
			return ctx.Err()
		})

		stop := harness.run(harness.worker)

		if got := harness.worker.Status().LastSyncAt; !got.Equal(progress.LastSyncEnd) {
			t.Errorf("Status().LastSyncAt = %v, want the saved end %v", got, progress.LastSyncEnd)
		}
		stop()
	})
}

func TestCorruptProgressEndsSync(t *testing.T) {
	tests := []struct {
		name     string
		progress store.Progress
		extend   bool
	}{
		{"backfill start", store.Progress{BackfillFrom: "bad"}, false},
		{"activities mark", store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: "bad"}, false},
		{"health mark", store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: "bad"}, false},
		{"backfill start when extending", store.Progress{
			BackfillFrom: "bad", ActivitiesDoneTo: day(0), HealthDoneTo: day(0), LastSyncAt: base.Add(-time.Hour),
		}, true},
		{"extension end", store.Progress{
			BackfillFrom: monthsAgo(24), ActivitiesDoneTo: monthsAgo(20),
			ActivitiesExtendTo: "bad", ActivitiesResumeAt: day(0),
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t)
				harness.setProgress(test.progress)
				if test.extend {
					harness.worker.FetchAnotherYear()
				}

				harness.run(harness.worker)

				harness.wantState("idle")
				if !strings.Contains(harness.logs.String(), "level=ERROR") {
					t.Errorf("corrupt progress not logged as an error: %s", harness.logs.String())
				}
			})
		})
	}
}

func TestCorruptFailedItemEndsSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		if _, err := harness.db.RecordFailure(t.Context(), "activities:0000", "HTTP 500"); err != nil {
			t.Fatal(err)
		}

		harness.run(harness.worker)

		harness.wantState("idle")
		if !strings.Contains(harness.logs.String(), "level=ERROR") {
			t.Errorf("corrupt failed item not logged as an error: %s", harness.logs.String())
		}
	})
}

func TestThrottleDuringRetryOfSkippedChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failChunk(harness, mActivities, day(-337))
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		throttled := false
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mActivities && call.From == day(-337) && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		harness.fake.resetCalls()

		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()
		harness.wantState("throttled")
		advance(5 * time.Minute)

		var retries int
		for _, call := range harness.fake.callsTo(mActivities) {
			if call.From == day(-337) {
				retries++
			}
		}
		if retries != 2 {
			t.Errorf("requests for the skipped chunk = %d, want 2 (throttled, then fetched)", retries)
		}
		if count := harness.worker.Status().SkippedItems; count != 0 {
			t.Errorf("SkippedItems = %d, want 0", count)
		}
		harness.wantState("up_to_date")
	})
}

func TestThrottleAfterFailedChunkDoesNotRetryIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(2), DistanceM: 1000})
		// The run is already stored without splits; the window's activities fail.
		throttled := false
		harness.fake.setHook(func(_ context.Context, call call) error {
			switch {
			case call.Method == mActivities:
				return garminconnect.ErrServer
			case call.Method == mSeries && !throttled:
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		mustUpsertRun(t, harness.db, 1, monthsAgo(2))

		harness.run(harness.worker)
		advance(5 * time.Minute)
		synctest.Wait()

		if count := len(harness.fake.callsTo(mActivities)); count != 1 {
			t.Errorf("activity requests = %d, want 1 (the failed chunk waits for the next sync)", count)
		}
		if len(harness.splits(1)) != 1 {
			t.Error("splits not stored after the throttle")
		}
		harness.wantState("idle")
	})
}

// mustUpsertRun stores a 1 km run on day.
func mustUpsertRun(t *testing.T, db *store.Store, id int64, day string) {
	t.Helper()
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertActivity(t.Context(), store.Activity{
		ID: id, StartLocal: start, Day: day, TypeKey: "running", DistanceM: 1000, Raw: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
}
