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

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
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
		wantHealth := map[string]int{health.TypeDaily: 2, health.TypeSleep: 2, health.TypeHRV: 2, health.TypeVO2Max: 2}
		if got := harness.healthCounts(); fmt.Sprint(got) != fmt.Sprint(wantHealth) {
			t.Errorf("health counts = %v, want %v", got, wantHealth)
		}
		harness.wantState("up_to_date")
		progress := harness.progress()
		if progress.BackfillFrom != day(-365) || progress.ActivitiesDoneTo != day(0) || progress.HealthDoneTo != day(0) {
			t.Errorf("progress = %+v", progress)
		}
		if !progress.LastSyncAt.Equal(base) || !harness.worker.Status(t.Context()).LastSyncAt.Equal(base) {
			t.Errorf("LastSyncAt = %v (status %v), want %v", progress.LastSyncAt, harness.worker.Status(t.Context()).LastSyncAt, base)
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
		for _, recorded := range harness.syncErrors() {
			if recorded.Code != "interrupted" {
				t.Errorf("a shutdown was recorded as %+v", recorded)
			}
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
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		if got := harness.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored activities = %v, want [2] (1 deleted, 2 outside the window)", got)
		}
		if splits := harness.splits(1); len(splits) != 0 {
			t.Errorf("deleted run keeps splits %+v", splits)
		}
		done, total, err := activities.GetSplitCounts(t.Context(), harness.database)
		if err != nil || done != 1 || total != 1 {
			t.Errorf("GetSplitCounts = %d/%d, %v; want 1/1", done, total, err)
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

		recorded := harness.syncErrors()
		if len(recorded) != 3 {
			t.Fatalf("errors = %+v, want 3 failures", recorded)
		}
		for index, failure := range recorded {
			wantAttempt := 3 - index // newest first
			detail := detailOf(t, failure)
			if failure.Code != "failed" || detail.Phase != "splits" || detail.Item != garminsync.SplitsItem(7) ||
				detail.Attempt != wantAttempt || !strings.Contains(failure.Message, "server error") {
				t.Errorf("error %d = %+v", index, failure)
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

	recorded := harness.syncErrors()
	if len(recorded) != 3 || detailOf(t, recorded[0]).Item != item || detailOf(t, recorded[0]).Attempt != 3 {
		t.Fatalf("errors = %+v, want 3 failures of %s", recorded, item)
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

func TestSkippedChunkNeverRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-330)})
		skipChunk(harness, mActivities)

		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerRefresh)
		synctest.Wait()

		if retries := requestsBesidesWindow(harness.fake, mActivities); len(retries) != 0 {
			t.Errorf("activity requests besides the window = %+v, want none (dumped)", retries)
		}
		harness.wantSkipped(1)
		if row := harness.lastSync(); row.Trigger != "refresh" || row.Outcome != "done" {
			t.Errorf("sync = %+v, want a done refresh sync", row)
		}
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
		if got := harness.healthCounts()[health.TypeDaily]; got != 2 {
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
		if got := harness.healthCounts()[health.TypeSleep]; got != 2 {
			t.Errorf("sleep days = %d, want 2", got)
		}
		harness.wantState("up_to_date")
	})
}

func TestThrottleMidHealthChunkSkipsDoneTypes(t *testing.T) {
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
			if _, err := garminsync.RecordFailure(t.Context(), harness.database, item, "HTTP 500"); err != nil {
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

		if got := harness.worker.Status(t.Context()).LastSyncAt; !got.Equal(progress.LastSyncEnd) {
			t.Errorf("Status(ctx).LastSyncAt = %v, want the saved end %v", got, progress.LastSyncEnd)
		}
		stop()
	})
}

func TestCorruptProgressEndsSync(t *testing.T) {
	tests := []struct {
		name     string
		progress garminsync.Progress
		extend   bool
	}{
		{"backfill start", garminsync.Progress{BackfillFrom: "bad"}, false},
		{"activities mark", garminsync.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: "bad"}, false},
		{"health mark", garminsync.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: "bad"}, false},
		{
			"backfill start when extending",
			garminsync.Progress{
				BackfillFrom:     "bad",
				ActivitiesDoneTo: day(0),
				HealthDoneTo:     day(0),
				LastSyncAt:       base.Add(-time.Hour),
			},
			true,
		},
		{
			"extension end",
			garminsync.Progress{
				BackfillFrom:       monthsAgo(24),
				ActivitiesDoneTo:   monthsAgo(20),
				ActivitiesExtendTo: "bad",
				ActivitiesResumeAt: day(0),
			},
			false,
		},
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
		if _, err := garminsync.RecordFailure(t.Context(), harness.database, "activities:0000", "HTTP 500"); err != nil {
			t.Fatal(err)
		}

		harness.run(harness.worker)

		harness.wantState("idle")
		if !strings.Contains(harness.logs.String(), "level=ERROR") {
			t.Errorf("corrupt failed item not logged as an error: %s", harness.logs.String())
		}
	})
}

func TestThrottleDuringRetryOfFailedChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failChunk(harness, mActivities, day(-337))
		harness.run(harness.worker)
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
		harness.worker.Sync(garminsync.TriggerTimer)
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
			t.Errorf("requests for the failed chunk = %d, want 2 (throttled, then fetched)", retries)
		}
		if count := harness.worker.Status(t.Context()).SkippedItems; count != 0 {
			t.Errorf("GetSkippedItemCount = %d, want 0", count)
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
		mustUpsertRun(t, harness.database, 1, monthsAgo(2))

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
func mustUpsertRun(t *testing.T, database *db.DB, id int64, day string) {
	t.Helper()
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := activities.Upsert(
		t.Context(), database,
		activities.Activity{
			ID:         id,
			StartLocal: start,
			Day:        day,
			TypeKey:    "running",
			DistanceM:  1000,
			Raw:        []byte(`{}`),
		},
	); err != nil {
		t.Fatal(err)
	}
}

func TestChangedRunGetsSplitsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.failSeries(1)
		harness.run(harness.worker)
		giveUpSplits(t, harness.database, 1)

		harness.fake.setHook(nil)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 2000})
		harness.syncAgain()

		if count := len(harness.splits(1)); count != 2 {
			t.Errorf("changed run has %d splits, want 2: a changed run gets its splits fetched again", count)
		}
		harness.wantSkipped(0)
	})
}

func TestDeletedRunLosesSplitFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.failSeries(1)
		harness.run(harness.worker)

		harness.fake.setHook(nil)
		harness.fake.removeActivity(1)
		harness.syncAgain()

		items, err := garminsync.GetRetryableItems(t.Context(), harness.database, garminsync.SplitsItem(1))
		if err != nil || len(items) != 0 {
			t.Errorf("retryable splits items = %v, %v; want none for a deleted run", items, err)
		}
		harness.wantSkipped(0)
	})
}

func TestSyncFillsParentType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", TypeID: 1, ParentID: 17, Day: day(-3)})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "trail_running", TypeID: 6, ParentID: 1, Day: day(-2)})
		harness.fake.addActivity(fakeActivity{ID: 3, TypeKey: "indoor_rowing", TypeID: 15, ParentID: 29, Day: day(-1)})
		harness.run(harness.worker)

		got := map[int64]activities.Activity{}
		for _, activity := range harness.activities() {
			got[activity.ID] = activity
		}
		if trail := got[2]; trail.TypeID != 6 || trail.ParentTypeID != 1 || trail.ParentTypeKey != "running" {
			t.Errorf("trail run = %+v, want type 6, parent 1 key running", trail)
		}
		if rowing := got[3]; rowing.ParentTypeID != 29 || rowing.ParentTypeKey != "" {
			t.Errorf("rowing = %+v, want parent id 29 and no parent key", rowing)
		}
	})
}

func TestSyncFillsParentKeyWhenParentArrivesLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "trail_running", TypeID: 6, ParentID: 1, Day: day(-2)})
		harness.run(harness.worker)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", TypeID: 1, ParentID: 17, Day: day(-1)})
		harness.syncAgain()

		for _, activity := range harness.activities() {
			if activity.ID == 2 && activity.ParentTypeKey != "running" {
				t.Errorf("trail run parent key = %q, want running", activity.ParentTypeKey)
			}
		}
	})
}

func TestChangedRunClearedWhenTheChunkFailsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.failSeries(1)
		harness.run(harness.worker)
		giveUpSplits(t, harness.database, 1)

		// Run 1 changes and run 2 is deleted in Garmin; the delete fails.
		harness.fake.setHook(nil)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 2000})
		harness.fake.removeActivity(2)
		if _, err := harness.database.SQL().ExecContext(
			t.Context(),
			"CREATE TRIGGER fail_delete BEFORE DELETE ON activities BEGIN SELECT RAISE(ABORT, 'injected failure'); END",
		); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		harness.syncAgain()

		givenUp, err := garminsync.GetGivenUpSplits(t.Context(), harness.database)
		if err != nil || len(givenUp) != 0 {
			t.Errorf("given-up splits = %v, %v; want run 1 cleared although the chunk failed after it", givenUp, err)
		}
	})
}
