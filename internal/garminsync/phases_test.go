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

func TestBackfillStoresTwelveMonths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for i, d := range []string{monthsAgo(13), day(-367), day(-366), day(-200), day(0)} {
			h.g.addActivity(fakeActivity{ID: int64(i + 1), TypeKey: "strength_training", Day: d})
		}
		h.g.addHealthDays(monthsAgo(13), day(-367), day(-366), day(0))

		h.run(h.w)

		// 12 months back is day(-365); one extra day is fetched before it.
		if got, want := h.activityDays(), []string{day(-366), day(-200), day(0)}; !slices.Equal(got, want) {
			t.Errorf("activity days = %v, want %v", got, want)
		}
		wantHealth := map[string]int{store.KindDaily: 2, store.KindSleep: 2, store.KindHRV: 2, store.KindVO2Max: 2}
		if got := h.healthCounts(); fmt.Sprint(got) != fmt.Sprint(wantHealth) {
			t.Errorf("health counts = %v, want %v", got, wantHealth)
		}
		acts := h.g.callsTo(mActivities)
		if len(acts) != 13 {
			t.Errorf("activity requests = %d, want 13 chunks of at most 30 days", len(acts))
		}
		if got, want := acts[0].From, day(-366); got != want {
			t.Errorf("first request from %s, want %s", got, want)
		}
		if got, want := acts[len(acts)-1].To, day(1); got != want {
			t.Errorf("last request to %s, want %s", got, want)
		}
		for _, m := range []string{mDailies, mSleep, mHRV, mVO2Max} {
			if n := len(h.g.callsTo(m)); n != 13 {
				t.Errorf("%s requests = %d, want 13", m, n)
			}
		}
		h.wantState("up_to_date")
		p := h.progress()
		if p.BackfillFrom != day(-365) || p.ActivitiesDoneTo != day(0) || p.HealthDoneTo != day(0) {
			t.Errorf("progress = %+v", p)
		}
		if !p.LastSyncAt.Equal(base) || !h.w.Status().LastSyncAt.Equal(base) {
			t.Errorf("LastSyncAt = %v (status %v), want %v", p.LastSyncAt, h.w.Status().LastSyncAt, base)
		}
	})
}

func TestBackfillResumesAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for i, d := range []string{day(-360), day(-320), day(-280), day(-10)} {
			h.g.addActivity(fakeActivity{ID: int64(i + 1), TypeKey: "strength_training", Day: d})
		}
		ctx, cancel := context.WithCancel(t.Context())
		h.g.setHook(func(ctx context.Context, c call) error {
			if c.Method == mActivities && len(h.g.callsTo(mActivities)) == 3 {
				cancel()
				return ctx.Err()
			}
			return nil
		})
		done := make(chan struct{})
		go func() {
			h.w.Run(ctx)
			close(done)
		}()
		<-done
		firstRun := h.g.callsTo(mActivities)
		if got := h.progress().ActivitiesDoneTo; got != day(-308) {
			t.Fatalf("ActivitiesDoneTo after stop = %s, want %s (end of chunk 2)", got, day(-308))
		}
		if len(h.events()) != 0 {
			t.Errorf("a shutdown was logged as a failure: %+v", h.events())
		}

		h.g.setHook(nil)
		h.g.resetCalls()
		h.w = h.newWorker()
		h.run(h.w)

		resumed := h.g.callsTo(mActivities)
		if got, want := resumed[0].From, day(-308); got != want {
			t.Errorf("resumed from %s, want %s (chunk 3 with its extra day)", got, want)
		}
		for _, c := range resumed {
			if c.From < firstRun[2].From {
				t.Errorf("chunk fetched again after restart: %+v", c)
			}
		}
		if got, want := h.activityIDs(), []int64{1, 2, 3, 4}; !slices.Equal(got, want) {
			t.Errorf("stored activities = %v, want %v", got, want)
		}
		h.wantState("up_to_date")
	})
}

func TestDeletedInGarminRemovedWithinWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-30), DistanceM: 1000})
		h.run(h.w)
		if len(h.splits(1)) == 0 {
			t.Fatal("run 1 has no splits before the delete")
		}

		h.g.removeActivity(1)
		h.g.removeActivity(2)
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if got := h.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored activities = %v, want [2] (1 deleted, 2 outside the window)", got)
		}
		if s := h.splits(1); len(s) != 0 {
			t.Errorf("deleted run keeps splits %+v", s)
		}
		done, total, err := h.st.SplitCounts(t.Context())
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
	})
}

func TestFailedItemSkippedAfterThreeAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(h, &failing)

		h.run(h.w)
		h.wantState("up_to_date")
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems after 1 failure = %d, want 0", n)
		}
		h.syncAgain()
		h.syncAgain()

		events := h.events()
		if len(events) != 3 {
			t.Fatalf("events = %+v, want 3 failures", events)
		}
		for i, e := range events {
			wantAttempt := 3 - i // newest first
			if e.Kind != "failed" || e.Phase != "splits" || e.Item != store.SplitsItem(7) ||
				e.Attempt != wantAttempt || !strings.Contains(e.Reason, "server error") {
				t.Errorf("event %d = %+v", i, e)
			}
		}
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Errorf("SkippedItems = %d, want 1", n)
		}
		h.wantState("up_to_date")
		if !strings.Contains(h.logs.String(), "level=WARN") {
			t.Error("no warning logged for the failures")
		}

		h.syncAgain()
		if n := len(h.g.callsTo(mSeries)); n != 3 {
			t.Errorf("series requests = %d, want 3 (skipped on the 4th sync)", n)
		}

		failing = false
		if err := h.st.ResetSkipped(t.Context()); err != nil {
			t.Fatal(err)
		}
		h.syncAgain()
		if n := len(h.g.callsTo(mSeries)); n != 4 {
			t.Errorf("series requests = %d, want 4 (retried after ResetSkipped)", n)
		}
		if len(h.splits(7)) != 1 {
			t.Error("splits not stored after the retry")
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems after success = %d, want 0", n)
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
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
				// The second chunk starts at day(-336) and is fetched from a day earlier.
				failChunk(h, tc.method, day(-337))

				h.run(h.w)
				// The backfill stops at the failed chunk; the other phases go on.
				h.wantState("idle")
				if !h.progress().LastSyncAt.IsZero() {
					t.Error("LastSyncAt set by an incomplete sync")
				}
				if got := h.activityIDs(); tc.method == mActivities && len(got) != 0 {
					t.Errorf("activities after the failed chunk were stored: %v", got)
				}
				h.syncAgain()
				h.wantState("idle")
				h.syncAgain()

				events := h.events()
				if len(events) != 3 || events[0].Item != tc.item || events[0].Attempt != 3 {
					t.Fatalf("events = %+v, want 3 failures of %s", events, tc.item)
				}
				h.wantState("up_to_date")
				if n := h.w.Status().SkippedItems; n != 1 {
					t.Errorf("SkippedItems = %d, want 1", n)
				}
				if len(h.splits(1)) != 1 {
					t.Error("the run after the skipped chunk has no splits")
				}
			})
		})
	}
}

func TestSkippedChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-330)})
		// The second chunk, day(-336) to day(-308), is fetched from a day earlier.
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Fatalf("SkippedItems = %d, want 1", n)
		}
		h.g.setHook(nil)
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		var retries []call
		for _, c := range h.g.callsTo(mActivities) {
			if c.From != day(-3) { // the sync window
				retries = append(retries, c)
			}
		}
		if len(retries) != 1 || retries[0].From != day(-337) {
			t.Errorf("activity requests besides the window = %+v, want one for the skipped chunk", retries)
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored activities = %v, want [1]", got)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
		h.wantState("up_to_date")

		// Retried once is enough: the next sync fetches only its window.
		h.g.resetCalls()
		h.syncAgain()
		if calls := h.g.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests on the next sync = %+v, want only the window", calls)
		}
	})
}

func TestSkippedHealthChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-330))
		failChunk(h, mSleep, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		h.g.setHook(nil)
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if calls := h.g.callsTo(mSleep); len(calls) != 2 || calls[0].From != day(-337) && calls[1].From != day(-337) {
			t.Errorf("sleep requests = %+v, want the window and the skipped chunk", calls)
		}
		if calls := h.g.callsTo(mDailies); len(calls) != 1 {
			t.Errorf("daily requests = %+v, want only the window (the other kinds weren't skipped)", calls)
		}
		if got := h.healthCounts()[store.KindSleep]; got != 1 {
			t.Errorf("sleep days = %d, want 1", got)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
	})
}

func TestRetryOfSkippedChunkFailsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if n := len(h.g.callsTo(mActivities)); n != 2 {
			t.Errorf("activity requests = %d, want 2 (window and one retry)", n)
		}
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Errorf("SkippedItems = %d, want 1 (skipped again)", n)
		}
		h.wantState("up_to_date")
	})
}

// wantOnlyNewYear checks that the range requests since the last resetCalls
// asked only for the added year (base-730 to base-366) and the sync window.
func wantOnlyNewYear(t *testing.T, g *fakeGarmin) {
	t.Helper()
	for _, m := range rangeMethods {
		covered := map[string]bool{}
		for _, c := range g.callsTo(m) {
			switch {
			case c.From == day(-3) && c.To == day(1): // the sync window
			case c.From >= day(-731) && c.To <= day(-365):
				covered[c.From] = true
			default:
				t.Errorf("%s request %s to %s is outside the added year", m, c.From, c.To)
			}
		}
		if !covered[day(-731)] {
			t.Errorf("%s: the added year's first chunk wasn't requested", m)
		}
	}
}

func TestFetchAnotherYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(18), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addHealthDays(monthsAgo(18), day(-1))
		h.run(h.w)
		if got := h.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Fatalf("stored before = %v, want [2]", got)
		}
		h.g.resetCalls()

		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored after = %v, want [1 2]", got)
		}
		if got := h.healthCounts()[store.KindDaily]; got != 2 {
			t.Errorf("daily days = %d, want 2", got)
		}
		wantOnlyNewYear(t, h.g)
		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the older run", calls)
		}
		p := h.progress()
		if p.ActivitiesExtendTo != "" || p.ActivitiesResumeAt != "" || p.HealthExtendTo != "" || p.HealthResumeAt != "" {
			t.Errorf("extension still pending: %+v", p)
		}
		h.wantState("up_to_date")

		// The next sync is back to its window.
		h.g.resetCalls()
		h.syncAgain()
		if calls := h.g.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests after extending = %+v, want only the window", calls)
		}
	})
}

func TestFetchAnotherYearResumesAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: monthsAgo(20)})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: monthsAgo(14)})
		h.g.addHealthDays(monthsAgo(20), monthsAgo(14))
		stop := h.run(h.w)
		h.g.resetCalls()

		// Stop as the third chunk of the added year's activities starts.
		h.g.setHook(func(ctx context.Context, c call) error {
			if c.Method == mActivities && c.From < day(-365) && len(h.g.callsTo(mActivities)) == 3 {
				go stop()
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()
		firstRun := h.g.callsTo(mActivities)
		if len(firstRun) != 3 {
			t.Fatalf("activity requests before the stop = %+v, want 3", firstRun)
		}

		h.g.setHook(nil)
		h.w = h.newWorker()
		h.run(h.w)

		wantOnlyNewYear(t, h.g)
		seen := map[string]int{}
		for _, c := range h.g.callsTo(mActivities) {
			seen[c.From]++
		}
		for from, n := range seen {
			if n > 1 && from != firstRun[2].From {
				t.Errorf("activities from %s requested %d times", from, n)
			}
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored = %v, want [1 2]", got)
		}
		if got := h.healthCounts()[store.KindSleep]; got != 2 {
			t.Errorf("sleep days = %d, want 2", got)
		}
		h.wantState("up_to_date")
	})
}

func TestThrottleMidHealthChunkSkipsDoneKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addHealthDays(day(-1))
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mHRV && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})

		h.run(h.w)
		advance(5 * time.Minute)

		for m, want := range map[string]int{mDailies: 1, mSleep: 1, mHRV: 2, mVO2Max: 1} {
			if n := len(h.g.callsTo(m)); n != want {
				t.Errorf("%s requests = %d, want %d", m, n, want)
			}
		}
		h.wantState("up_to_date")
	})
}

func TestEveryRetryableChunkRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-300)})
		// Two failed chunks the mark has passed; the earlier one fails again.
		for _, item := range []string{"activities:" + day(-337), "activities:" + day(-308)} {
			if _, err := h.st.RecordFailure(t.Context(), item, "HTTP 500"); err != nil {
				t.Fatal(err)
			}
		}
		failChunk(h, mActivities, day(-338))

		h.run(h.w)

		retried := map[string]bool{}
		for _, c := range h.g.callsTo(mActivities) {
			retried[c.From] = true
		}
		if !retried[day(-338)] || !retried[day(-309)] {
			t.Errorf("activity requests = %+v, want both failed chunks retried", h.g.callsTo(mActivities))
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored = %v, want [1]", got)
		}
	})
}

func TestStatusShowsLastSyncEndAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		p := syncedProgress(2 * time.Hour)
		p.LastSyncEnd = base.Add(-time.Hour)
		h.setProgress(p)
		h.g.setHook(func(ctx context.Context, _ call) error {
			<-ctx.Done() // hold the first request, so Status is read mid-sync
			return ctx.Err()
		})

		stop := h.run(h.w)

		if got := h.w.Status().LastSyncAt; !got.Equal(p.LastSyncEnd) {
			t.Errorf("Status().LastSyncAt = %v, want the saved end %v", got, p.LastSyncEnd)
		}
		stop()
	})
}

func TestCorruptProgressEndsSync(t *testing.T) {
	tests := []struct {
		name   string
		p      store.Progress
		extend bool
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
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.setProgress(tc.p)
				if tc.extend {
					h.w.FetchAnotherYear()
				}

				h.run(h.w)

				h.wantState("idle")
				if !strings.Contains(h.logs.String(), "level=ERROR") {
					t.Errorf("corrupt progress not logged as an error: %s", h.logs.String())
				}
			})
		})
	}
}

func TestCorruptFailedItemEndsSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		if _, err := h.st.RecordFailure(t.Context(), "activities:0000", "HTTP 500"); err != nil {
			t.Fatal(err)
		}

		h.run(h.w)

		h.wantState("idle")
		if !strings.Contains(h.logs.String(), "level=ERROR") {
			t.Errorf("corrupt failed item not logged as an error: %s", h.logs.String())
		}
	})
}

func TestThrottleDuringRetryOfSkippedChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mActivities && c.From == day(-337) && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()
		h.wantState("throttled")
		advance(5 * time.Minute)

		var retries int
		for _, c := range h.g.callsTo(mActivities) {
			if c.From == day(-337) {
				retries++
			}
		}
		if retries != 2 {
			t.Errorf("requests for the skipped chunk = %d, want 2 (throttled, then fetched)", retries)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
		h.wantState("up_to_date")
	})
}

func TestThrottleAfterFailedChunkDoesNotRetryIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(2), DistanceM: 1000})
		// The run is already stored without splits; the window's activities fail.
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			switch {
			case c.Method == mActivities:
				return garminconnect.ErrServer
			case c.Method == mSeries && !throttled:
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		mustUpsertRun(t, h.st, 1, monthsAgo(2))

		h.run(h.w)
		advance(5 * time.Minute)
		synctest.Wait()

		if n := len(h.g.callsTo(mActivities)); n != 1 {
			t.Errorf("activity requests = %d, want 1 (the failed chunk waits for the next sync)", n)
		}
		if len(h.splits(1)) != 1 {
			t.Error("splits not stored after the throttle")
		}
		h.wantState("idle")
	})
}

// mustUpsertRun stores a 1 km run on day.
func mustUpsertRun(t *testing.T, st *store.Store, id int64, day string) {
	t.Helper()
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertActivity(t.Context(), store.Activity{
		ID: id, StartLocal: start, Day: day, TypeKey: "running", DistanceM: 1000, Raw: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
}
