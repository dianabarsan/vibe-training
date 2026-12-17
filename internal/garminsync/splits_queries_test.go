package garminsync_test

import (
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestSplitsRoundTripAndReplace(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := garminsync.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	got, err := garminsync.Splits(ctx, database, 2)
	if err != nil {
		t.Fatalf("Splits: %v", err)
	}
	if !slices.Equal(got, testSplits) {
		t.Errorf("Splits = %+v, want %+v", got, testSplits)
	}
	replacement := []garminsync.Split{{Index: 0, DistanceM: 800, DurationS: 240, Partial: true}}
	if err := garminsync.ReplaceSplits(ctx, database, 2, replacement); err != nil {
		t.Fatalf("ReplaceSplits again: %v", err)
	}
	if got, err := garminsync.Splits(ctx, database, 2); err != nil || !slices.Equal(got, replacement) {
		t.Errorf("after replace: Splits = %+v, %v; want %+v", got, err, replacement)
	}
}

func TestReplaceSplitsClearsNoSplitsMark(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	mustUpsert(t, database, run(1, "2026-12-01"))
	if err := garminsync.MarkNoSplits(ctx, database, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if err := garminsync.ReplaceSplits(ctx, database, 1, []garminsync.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := garminsync.MarkNoSplits(ctx, database, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, err := garminsync.Splits(ctx, database, 1); err != nil || len(got) != 0 {
		t.Errorf("after MarkNoSplits: Splits = %v, %v; want none", got, err)
	}
	if done, total, err := garminsync.SplitCounts(ctx, database); err != nil || done != 1 || total != 1 {
		t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
	}
}

func TestReplaceSplitsWithNoneMarksNoSplits(t *testing.T) {
	for name, splits := range map[string][]garminsync.Split{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			database := openStore(t)
			ctx := t.Context()
			mustUpsert(t, database, run(1, "2026-12-01"))
			if err := garminsync.ReplaceSplits(ctx, database, 1, splits); err != nil {
				t.Fatalf("ReplaceSplits: %v", err)
			}
			if ids, err := garminsync.RunsNeedingSplits(ctx, database, 10); err != nil || len(ids) != 0 {
				t.Errorf("RunsNeedingSplits = %v, %v; want none", ids, err)
			}
			if done, total, err := garminsync.SplitCounts(ctx, database); err != nil || done != 1 || total != 1 {
				t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
			}
		})
	}
}
