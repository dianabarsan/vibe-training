package activities_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestGetRunsNeedingSplitsNewestFirst(t *testing.T) {
	database := threeRunsAndStrength(t)
	if got, want := runsNeedingSplits(t, database), []int64{2, 3, 1}; !slices.Equal(got, want) {
		t.Errorf("GetRunsNeedingSplits = %v, want %v (newest first, no strength)", got, want)
	}
	if ids, err := activities.GetRunsNeedingSplits(t.Context(), database, 1); err != nil || !slices.Equal(ids, []int64{2}) {
		t.Errorf("GetRunsNeedingSplits(limit 1) = %v, %v; want [2]", ids, err)
	}
}

func TestRunsWithSplitsOrNoSplitsNoLongerNeedThem(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := activities.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.MarkNoSplits(ctx, database, 3); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	if got, want := runsNeedingSplits(t, database), []int64{1}; !slices.Equal(got, want) {
		t.Errorf("after splits: RunsNeedingSplits = %v, want %v", got, want)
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
	if err := activities.MarkNoSplits(ctx, database, 99); err == nil {
		t.Error("MarkNoSplits for unknown activity succeeded, want error")
	}
}

func TestLimitMustBePositive(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	calls := map[string]func(limit int) error{
		"GetLatest":            func(count int) error { _, err := activities.GetLatest(ctx, database, count); return err },
		"GetRunsNeedingSplits": func(count int) error { _, err := activities.GetRunsNeedingSplits(ctx, database, count); return err },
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

func TestFetchSplitsNoDistance(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.addActivity(fakeActivity{ID: 9, TypeKey: "treadmill_running", Day: "2026-12-02"})

	if _, err := activities.FetchSplits(t.Context(), fake, 9); !errors.Is(err, garminconnect.ErrNoDistance) {
		t.Errorf("FetchSplits error = %v, want ErrNoDistance", err)
	}
}

func TestFetchSplitsComputesKilometres(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.addActivity(fakeActivity{ID: 9, TypeKey: "running", Day: "2026-12-02", DistanceM: 2000})

	splits, err := activities.FetchSplits(t.Context(), fake, 9)
	if err != nil || len(splits) != 2 || splits[0].DistanceM != 1000 {
		t.Errorf("FetchSplits = %+v, %v; want two 1 km splits", splits, err)
	}
}

func TestSplitsReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetSplits":            func() error { _, err := activities.GetSplits(ctx, database, 1); return err },
			"MarkNoSplits":         func() error { return activities.MarkNoSplits(ctx, database, 1) },
			"GetRunsNeedingSplits": func() error { _, err := activities.GetRunsNeedingSplits(ctx, database, 1); return err },
		}
	})
}

func TestNeedsSplits(t *testing.T) {
	database := threeRunsAndStrength(t)
	ctx := t.Context()
	if err := activities.ReplaceSplits(ctx, database, 2, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.MarkNoSplits(ctx, database, 3); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}
	for _, test := range []struct {
		name string
		id   int64
		want bool
	}{
		{"run without splits", 1, true},
		{"run with splits", 2, false},
		{"run marked no splits", 3, false},
		{"not a run", 4, false},
		{"unknown", 99, false},
	} {
		got, err := activities.NeedsSplits(ctx, database, test.id)
		if err != nil {
			t.Fatalf("%s: NeedsSplits: %v", test.name, err)
		}
		if got != test.want {
			t.Errorf("%s: NeedsSplits(%d) = %v, want %v", test.name, test.id, got, test.want)
		}
	}
}

func TestNeedsSplitsReportsStoreErrors(t *testing.T) {
	database := openStore(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := activities.NeedsSplits(t.Context(), database, 1); err == nil {
		t.Error("NeedsSplits on a closed database succeeded")
	}
}
