package activities_test

import (
	"context"
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestSplitsRoundTripAndReplace(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := activities.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	got, err := activities.GetSplits(ctx, database, 2)
	if err != nil {
		t.Fatalf("GetSplits: %v", err)
	}
	if !slices.Equal(got, testSplits) {
		t.Errorf("GetSplits = %+v, want %+v", got, testSplits)
	}
	replacement := []activities.Split{{Index: 0, DistanceM: 800, DurationS: 240, Partial: true}}
	if err := activities.ReplaceSplits(ctx, database, 2, replacement); err != nil {
		t.Fatalf("ReplaceSplits again: %v", err)
	}
	if got, err := activities.GetSplits(ctx, database, 2); err != nil || !slices.Equal(got, replacement) {
		t.Errorf("after replace: Splits = %+v, %v; want %+v", got, err, replacement)
	}
}

func TestReplaceSplitsClearsNoSplitsMark(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	mustUpsert(t, database, run(1, "2026-12-01"))
	if err := activities.MarkNoSplits(ctx, database, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if err := activities.ReplaceSplits(ctx, database, 1, []activities.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.MarkNoSplits(ctx, database, 1); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, err := activities.GetSplits(ctx, database, 1); err != nil || len(got) != 0 {
		t.Errorf("after MarkNoSplits: Splits = %v, %v; want none", got, err)
	}
	if done, total, err := activities.GetSplitCounts(ctx, database); err != nil || done != 1 || total != 1 {
		t.Errorf("GetSplitCounts = %d/%d, %v; want 1/1", done, total, err)
	}
}

func TestReplaceSplitsWithNoneMarksNoSplits(t *testing.T) {
	for name, splits := range map[string][]activities.Split{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			database := openStore(t)
			ctx := t.Context()
			mustUpsert(t, database, run(1, "2026-12-01"))
			if err := activities.ReplaceSplits(ctx, database, 1, splits); err != nil {
				t.Fatalf("ReplaceSplits: %v", err)
			}
			if ids, err := activities.GetRunsNeedingSplits(ctx, database, 10); err != nil || len(ids) != 0 {
				t.Errorf("GetRunsNeedingSplits = %v, %v; want none", ids, err)
			}
			if done, total, err := activities.GetSplitCounts(ctx, database); err != nil || done != 1 || total != 1 {
				t.Errorf("GetSplitCounts = %d/%d, %v; want 1/1", done, total, err)
			}
		})
	}
}

func TestSplitQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"ReplaceSplits":  func() error { return activities.ReplaceSplits(ctx, database, 1, nil) },
			"GetSplitCounts": func() error { _, _, err := activities.GetSplitCounts(ctx, database); return err },
		}
	})
}
