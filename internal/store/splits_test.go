package store_test

import (
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// threeRunsAndStrength stores runs 1-3 on 1, 3 and 2 December and a strength
// session (4) on 4 December.
func threeRunsAndStrength(t *testing.T) *store.Store {
	t.Helper()
	db := openStore(t)
	mustUpsert(t, db, run(1, "2026-12-01"))
	mustUpsert(t, db, run(2, "2026-12-03"))
	mustUpsert(t, db, run(3, "2026-12-02"))
	strength := run(4, "2026-12-04")
	strength.TypeKey = "strength_training"
	mustUpsert(t, db, strength)
	return db
}

// runsNeedingSplits returns up to 10 runs needing splits.
func runsNeedingSplits(t *testing.T, db *store.Store) []int64 {
	t.Helper()
	ids, err := db.RunsNeedingSplits(t.Context(), 10)
	if err != nil {
		t.Fatalf("RunsNeedingSplits: %v", err)
	}
	return ids
}

var testSplits = []store.Split{
	{Index: 0, DistanceM: 1000, DurationS: 300, AvgHR: 140},
	{Index: 1, DistanceM: 1000, DurationS: 295, AvgHR: 150},
	{Index: 2, DistanceM: 400, DurationS: 130, AvgHR: 155, Partial: true},
}

func TestRunsNeedingSplitsNewestFirst(t *testing.T) {
	db := threeRunsAndStrength(t)
	if got, want := runsNeedingSplits(t, db), []int64{2, 3, 1}; !slices.Equal(got, want) {
		t.Errorf("RunsNeedingSplits = %v, want %v (newest first, no strength)", got, want)
	}
	if ids, err := db.RunsNeedingSplits(t.Context(), 1); err != nil || !slices.Equal(ids, []int64{2}) {
		t.Errorf("RunsNeedingSplits(limit 1) = %v, %v; want [2]", ids, err)
	}
}

func TestRunsWithSplitsOrNoSplitsNoLongerNeedThem(t *testing.T) {
	db := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := db.ReplaceSplits(ctx, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := db.MarkNoSplits(ctx, 3); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, want := runsNeedingSplits(t, db), []int64{1}; !slices.Equal(got, want) {
		t.Errorf("after splits: RunsNeedingSplits = %v, want %v", got, want)
	}
	done, total, err := db.SplitCounts(ctx)
	if err != nil {
		t.Fatalf("SplitCounts: %v", err)
	}
	if done != 2 || total != 3 {
		t.Errorf("SplitCounts = %d/%d, want 2/3", done, total)
	}
}

func TestSplitsRoundTripAndReplace(t *testing.T) {
	db := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := db.ReplaceSplits(ctx, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	got, err := db.Splits(ctx, 2)
	if err != nil {
		t.Fatalf("Splits: %v", err)
	}
	if !slices.Equal(got, testSplits) {
		t.Errorf("Splits = %+v, want %+v", got, testSplits)
	}
	replacement := []store.Split{{Index: 0, DistanceM: 800, DurationS: 240, Partial: true}}
	if err := db.ReplaceSplits(ctx, 2, replacement); err != nil {
		t.Fatalf("ReplaceSplits again: %v", err)
	}
	if got, err := db.Splits(ctx, 2); err != nil || !slices.Equal(got, replacement) {
		t.Errorf("after replace: Splits = %+v, %v; want %+v", got, err, replacement)
	}
}

func TestReplaceSplitsClearsNoSplitsMark(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	mustUpsert(t, db, run(1, "2026-12-01"))
	if err := db.MarkNoSplits(ctx, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if err := db.ReplaceSplits(ctx, 1, []store.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := db.MarkNoSplits(ctx, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, err := db.Splits(ctx, 1); err != nil || len(got) != 0 {
		t.Errorf("after MarkNoSplits: Splits = %v, %v; want none", got, err)
	}
	if done, total, err := db.SplitCounts(ctx); err != nil || done != 1 || total != 1 {
		t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
	}
}

func TestSplitsForUnknownActivity(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	if err := db.ReplaceSplits(ctx, 99, []store.Split{{Index: 0}}); err == nil {
		t.Error("ReplaceSplits for unknown activity succeeded, want error")
	}
	if err := db.MarkNoSplits(ctx, 99); err == nil {
		t.Error("MarkNoSplits for unknown activity succeeded, want error")
	}
}

func TestRunsNeedingSplitsSkipsFailedRuns(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	mustUpsert(t, db, run(1, "2026-12-01"))
	item := store.SplitsItem(1)
	for range store.MaxAttempts - 1 {
		if _, err := db.RecordFailure(ctx, item, "server error"); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}
	if ids, err := db.RunsNeedingSplits(ctx, 10); err != nil || len(ids) != 1 {
		t.Fatalf("before skip: RunsNeedingSplits = %v, %v; want [1]", ids, err)
	}
	if _, err := db.RecordFailure(ctx, item, "server error"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if ids, err := db.RunsNeedingSplits(ctx, 10); err != nil || len(ids) != 0 {
		t.Errorf("after skip: RunsNeedingSplits = %v, %v; want none", ids, err)
	}
	if err := db.ResetSkipped(ctx); err != nil {
		t.Fatalf("ResetSkipped: %v", err)
	}
	if ids, err := db.RunsNeedingSplits(ctx, 10); err != nil || len(ids) != 1 {
		t.Errorf("after reset: RunsNeedingSplits = %v, %v; want [1]", ids, err)
	}
}

func TestChangedRunGetsSplitsRetried(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	activity := run(1, "2026-12-01")
	mustUpsert(t, db, activity)
	for range store.MaxAttempts {
		if _, err := db.RecordFailure(ctx, store.SplitsItem(activity.ID), "HTTP 500"); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}

	activity.DistanceM += 100
	mustUpsert(t, db, activity)

	if ids, err := db.RunsNeedingSplits(ctx, 10); err != nil || !slices.Equal(ids, []int64{1}) {
		t.Errorf("changed run: RunsNeedingSplits = %v, %v; want [1]", ids, err)
	}
	if count, err := db.SkippedItems(ctx); err != nil || count != 0 {
		t.Errorf("changed run: SkippedItems = %d, %v; want 0", count, err)
	}
	if got, err := db.RecordFailure(ctx, store.SplitsItem(activity.ID), "HTTP 500"); err != nil || got != 1 {
		t.Errorf("changed run: attempts = %d, %v; want a fresh count of 1", got, err)
	}
}

func TestReplaceSplitsWithNoneMarksNoSplits(t *testing.T) {
	for name, splits := range map[string][]store.Split{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			db := openStore(t)
			ctx := t.Context()
			mustUpsert(t, db, run(1, "2026-12-01"))
			if err := db.ReplaceSplits(ctx, 1, splits); err != nil {
				t.Fatalf("ReplaceSplits: %v", err)
			}
			if ids, err := db.RunsNeedingSplits(ctx, 10); err != nil || len(ids) != 0 {
				t.Errorf("RunsNeedingSplits = %v, %v; want none", ids, err)
			}
			if done, total, err := db.SplitCounts(ctx); err != nil || done != 1 || total != 1 {
				t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
			}
		})
	}
}

func TestLimitMustBePositive(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	calls := map[string]func(limit int) error{
		"LatestActivities":  func(count int) error { _, err := db.LatestActivities(ctx, count); return err },
		"RunsNeedingSplits": func(count int) error { _, err := db.RunsNeedingSplits(ctx, count); return err },
		"Events":            func(count int) error { _, err := db.Events(ctx, count); return err },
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
