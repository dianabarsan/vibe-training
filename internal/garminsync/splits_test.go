package garminsync_test

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSplitsComputedForRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-3), DistanceM: 2500})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: day(-2)})

		h.run(h.w)

		got := h.splits(1)
		if len(got) != 3 || got[0].DistanceM != 1000 || !got[2].Partial || got[2].DistanceM != 500 {
			t.Errorf("run splits = %+v, want 2 full km and a 500 m partial", got)
		}
		if got[0].DurationS != 300 || got[0].AvgHR != 150 || got[0].Index != 1 {
			t.Errorf("first split = %+v, want 300 s at 150 bpm", got[0])
		}
		if s := h.splits(2); len(s) != 0 {
			t.Errorf("strength splits = %+v, want none", s)
		}
		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the run", calls)
		}
	})
}

func TestTreadmillRunWithoutDistance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})

		h.run(h.w)
		h.w.Trigger()
		synctest.Wait()

		if s := h.splits(1); len(s) != 0 {
			t.Errorf("splits = %+v, want none", s)
		}
		if n := len(h.g.callsTo(mSeries)); n != 1 {
			t.Errorf("series requests = %d, want 1 (not retried)", n)
		}
		if e := h.events(); len(e) != 0 {
			t.Errorf("events = %+v, want none", e)
		}
		done, total, err := h.st.SplitCounts(t.Context())
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
	})
}

func TestChangedRunGetsNewSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.run(h.w)
		h.g.resetCalls()

		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 2000})
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the changed run", calls)
		}
		if n := len(h.splits(1)); n != 2 {
			t.Errorf("changed run has %d splits, want 2", n)
		}
		if n := len(h.splits(2)); n != 1 {
			t.Errorf("unchanged run has %d splits, want 1", n)
		}
	})
}

func TestRunThatStopsBeingARunLosesSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.run(h.w)
		h.g.resetCalls()

		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "walking", Day: day(-1), DistanceM: 1000})
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if s := h.splits(1); len(s) != 0 {
			t.Errorf("former run keeps splits %+v", s)
		}
		if n := len(h.g.callsTo(mSeries)); n != 0 {
			t.Errorf("series requests = %d, want 0", n)
		}
	})
}
