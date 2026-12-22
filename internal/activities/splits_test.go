package activities_test

import (
	"context"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestGetSplitCounts(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := activities.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.ReplaceSplits(ctx, database, 3, nil); err != nil {
		t.Fatalf("ReplaceSplits(none): %v", err)
	}
	done, total, err := activities.GetSplitCounts(ctx, database)
	if err != nil {
		t.Fatalf("GetSplitCounts: %v", err)
	}
	if done != 2 || total != 3 {
		t.Errorf("GetSplitCounts = %d/%d, want 2/3", done, total)
	}
}

func TestSplitsForUnknownActivity(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	if err := activities.ReplaceSplits(ctx, database, 99, []activities.Split{{Index: 0}}); err == nil {
		t.Error("ReplaceSplits for unknown activity succeeded, want error")
	}
}

func TestLimitMustBePositive(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	calls := map[string]func(limit int) error{
		"GetLatest": func(count int) error { _, err := activities.GetLatest(ctx, database, count); return err },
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

func TestSplitsReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetSplits": func() error { _, err := activities.GetSplits(ctx, database, 1); return err },
		}
	})
}
