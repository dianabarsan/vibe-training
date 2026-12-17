package garminsync_test

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestSplitsComputedForRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-3), DistanceM: 2500})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: day(-2)})

		harness.run(harness.worker)

		got := harness.splits(1)
		if len(got) != 3 || got[0].DistanceM != 1000 || !got[2].Partial || got[2].DistanceM != 500 {
			t.Errorf("run splits = %+v, want 2 full km and a 500 m partial", got)
		}
		if got[0].DurationS != 300 || got[0].AvgHR != 150 || got[0].Index != 1 || got[0].ElevGainM.V != 20 {
			t.Errorf("first split = %+v, want 300 s at 150 bpm, 20 m up", got[0])
		}
		if splits := harness.splits(2); len(splits) != 0 {
			t.Errorf("strength splits = %+v, want none", splits)
		}
		if calls := harness.fake.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the run", calls)
		}
	})
}

func TestTreadmillRunWithoutDistance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})

		harness.run(harness.worker)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		if splits := harness.splits(1); len(splits) != 0 {
			t.Errorf("splits = %+v, want none", splits)
		}
		if count := len(harness.fake.callsTo(mSeries)); count != 1 {
			t.Errorf("series requests = %d, want 1 (not retried)", count)
		}
		if recorded := harness.syncErrors(); len(recorded) != 0 {
			t.Errorf("errors = %+v, want none", recorded)
		}
		done, total, err := garminsync.SplitCounts(t.Context(), harness.database)
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
		if count := harness.worker.Status(t.Context()).SkippedItems; count != 0 {
			t.Errorf("SkippedItems = %d, want 0", count)
		}
	})
}

func TestChangedRunGetsNewSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.run(harness.worker)
		harness.fake.resetCalls()

		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 2000})
		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		if calls := harness.fake.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the changed run", calls)
		}
		if count := len(harness.splits(1)); count != 2 {
			t.Errorf("changed run has %d splits, want 2", count)
		}
		if count := len(harness.splits(2)); count != 1 {
			t.Errorf("unchanged run has %d splits, want 1", count)
		}
	})
}

func TestRunThatStopsBeingARunLosesSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.run(harness.worker)
		harness.fake.resetCalls()

		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "walking", Day: day(-1), DistanceM: 1000})
		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		if splits := harness.splits(1); len(splits) != 0 {
			t.Errorf("former run keeps splits %+v", splits)
		}
		if count := len(harness.fake.callsTo(mSeries)); count != 0 {
			t.Errorf("series requests = %d, want 0", count)
		}
	})
}

func TestRunsNeedingSplitsNewestFirst(t *testing.T) {
	database := threeRunsAndStrength(t)
	if got, want := runsNeedingSplits(t, database), []int64{2, 3, 1}; !slices.Equal(got, want) {
		t.Errorf("RunsNeedingSplits = %v, want %v (newest first, no strength)", got, want)
	}
	if ids, err := garminsync.RunsNeedingSplits(t.Context(), database, 1); err != nil || !slices.Equal(ids, []int64{2}) {
		t.Errorf("RunsNeedingSplits(limit 1) = %v, %v; want [2]", ids, err)
	}
}

func TestRunsWithSplitsOrNoSplitsNoLongerNeedThem(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := garminsync.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := garminsync.MarkNoSplits(ctx, database, 3); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, want := runsNeedingSplits(t, database), []int64{1}; !slices.Equal(got, want) {
		t.Errorf("after splits: RunsNeedingSplits = %v, want %v", got, want)
	}
	done, total, err := garminsync.SplitCounts(ctx, database)
	if err != nil {
		t.Fatalf("SplitCounts: %v", err)
	}
	if done != 2 || total != 3 {
		t.Errorf("SplitCounts = %d/%d, want 2/3", done, total)
	}
}

func TestSplitsForUnknownActivity(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	if err := garminsync.ReplaceSplits(ctx, database, 99, []garminsync.Split{{Index: 0}}); err == nil {
		t.Error("ReplaceSplits for unknown activity succeeded, want error")
	}
	if err := garminsync.MarkNoSplits(ctx, database, 99); err == nil {
		t.Error("MarkNoSplits for unknown activity succeeded, want error")
	}
}

func TestLimitMustBePositive(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	calls := map[string]func(limit int) error{
		"LatestActivities":  func(count int) error { _, err := garminsync.LatestActivities(ctx, database, count); return err },
		"RunsNeedingSplits": func(count int) error { _, err := garminsync.RunsNeedingSplits(ctx, database, count); return err },
	}
	for name, call := range calls {
		for _, limit := range []int{0, -1} {
			if err := call(limit); err == nil {
				t.Errorf("%s(limit %d) succeeded, want error", name, limit)
			}
		}
		if err := call(1); err != nil {
			t.Errorf("%s(limit 1): %v", name, err)
		}
	}
}

func TestGivenUpRunsDoNotHideUntriedRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		for _, id := range []int64{2, 3, 4} {
			harness.fake.addActivity(fakeActivity{ID: id, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		}
		harness.fake.failSeries(2, 3, 4)
		harness.run(harness.worker)
		for _, id := range []int64{2, 3, 4} {
			giveUpSplits(t, harness.database, id)
		}

		// Run 1 sorts after the given-up runs (same day, lower id).
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		harness.fake.resetCalls()
		harness.syncAgain()

		if count := len(harness.splits(1)); count != 1 {
			t.Errorf("untried run has %d splits, want 1", count)
		}
		if calls := harness.fake.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the untried run", calls)
		}
	})
}

func TestFetchSplitsNoDistance(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.addActivity(fakeActivity{ID: 9, TypeKey: "treadmill_running", Day: "2026-12-02"})

	if _, err := garminsync.FetchSplits(t.Context(), fake, 9); !errors.Is(err, garminconnect.ErrNoDistance) {
		t.Errorf("FetchSplits error = %v, want ErrNoDistance", err)
	}
}

func TestFetchSplitsComputesKilometres(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.addActivity(fakeActivity{ID: 9, TypeKey: "running", Day: "2026-12-02", DistanceM: 2000})

	splits, err := garminsync.FetchSplits(t.Context(), fake, 9)
	if err != nil || len(splits) != 2 || splits[0].DistanceM != 1000 {
		t.Errorf("FetchSplits = %+v, %v; want two 1 km splits", splits, err)
	}
}
