package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func run(id int64, day string) store.Activity {
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err) // a typo in a test literal
	}
	return store.Activity{
		ID:         id,
		StartLocal: start.Add(7 * time.Hour),
		Day:        day,
		TypeKey:    "running",
		Name:       "Morning Run",
		DistanceM:  10000,
		DurationS:  3000,
		AvgHR:      150,
		Raw:        json.RawMessage(`{"activityId":1}`),
	}
}

func mustUpsert(t *testing.T, s *store.Store, a store.Activity) bool {
	t.Helper()
	changed, err := s.UpsertActivity(t.Context(), a)
	if err != nil {
		t.Fatalf("UpsertActivity(%d): %v", a.ID, err)
	}
	return changed
}

func TestUpsertActivityReportsChanges(t *testing.T) {
	s := openStore(t)
	a := run(1, "2026-12-01")

	steps := []struct {
		name   string
		edit   func(*store.Activity)
		change bool
	}{
		{"new activity is a change", func(*store.Activity) {}, true},
		{"same activity is not a change", func(*store.Activity) {}, false},
		{"new name only is not a change", func(a *store.Activity) { a.Name = "Renamed" }, false},
		{"new heart rate only is not a change", func(a *store.Activity) { a.AvgHR = 151 }, false},
		{"distance changed", func(a *store.Activity) { a.DistanceM = 10100 }, true},
		{"duration changed", func(a *store.Activity) { a.DurationS = 3100 }, true},
		{"type changed", func(a *store.Activity) { a.TypeKey = "trail_running" }, true},
	}
	for _, st := range steps {
		st.edit(&a)
		if got := mustUpsert(t, s, a); got != st.change {
			t.Errorf("%s: changed = %v, want %v", st.name, got, st.change)
		}
	}

	got, err := s.LatestActivities(t.Context(), 10)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d activities, want 1", len(got))
	}
	if got[0].Name != "Renamed" || got[0].AvgHR != 151 {
		t.Errorf("non-change fields not stored: %+v", got[0])
	}
}

func TestUpsertActivityChangeResetsSplits(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	a := run(1, "2026-12-01")
	b := run(2, "2026-12-02")
	mustUpsert(t, s, a)
	mustUpsert(t, s, b)
	if err := s.ReplaceSplits(ctx, a.ID, []store.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := s.MarkNoSplits(ctx, b.ID); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}

	mustUpsert(t, s, a) // unchanged: splits kept
	if splits, err := s.Splits(ctx, a.ID); err != nil || len(splits) != 1 {
		t.Fatalf("unchanged upsert: splits = %v, %v; want 1 split", splits, err)
	}

	a.DistanceM = 10500
	b.DurationS = 3333
	mustUpsert(t, s, a)
	mustUpsert(t, s, b)
	if splits, err := s.Splits(ctx, a.ID); err != nil || len(splits) != 0 {
		t.Errorf("changed upsert: splits = %v, %v; want none", splits, err)
	}
	ids, err := s.RunsNeedingSplits(ctx, 10)
	if err != nil {
		t.Fatalf("RunsNeedingSplits: %v", err)
	}
	if len(ids) != 2 {
		t.Errorf("RunsNeedingSplits = %v, want both changed runs", ids)
	}
}

func TestStartLocalRoundTrip(t *testing.T) {
	s := openStore(t)
	zone := time.FixedZone("EET", 2*60*60)
	a := run(1, "2026-12-01")
	a.StartLocal = time.Date(2026, 12, 1, 23, 30, 15, 0, zone)
	mustUpsert(t, s, a)

	got, err := s.LatestActivities(t.Context(), 1)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	if !got[0].StartLocal.Equal(a.StartLocal) {
		t.Errorf("StartLocal = %v, want %v", got[0].StartLocal, a.StartLocal)
	}
	if got[0].StartLocal.Hour() != 23 {
		t.Errorf("wall clock lost: hour = %d, want 23", got[0].StartLocal.Hour())
	}
}

func TestLatestActivitiesNewestFirst(t *testing.T) {
	s := openStore(t)
	for i, day := range []string{"2026-11-30", "2026-12-02", "2026-12-01"} {
		mustUpsert(t, s, run(int64(i+1), day))
	}

	got, err := s.LatestActivities(t.Context(), 2)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	want := []string{"2026-12-02", "2026-12-01"}
	if len(got) != len(want) {
		t.Fatalf("got %d activities, want %d", len(got), len(want))
	}
	for i, a := range got {
		if a.Day != want[i] {
			t.Errorf("activity %d day = %s, want %s", i, a.Day, want[i])
		}
		if a.Raw != nil {
			t.Errorf("activity %d has Raw, want nil", i)
		}
		if a.TypeKey != "running" || a.Name != "Morning Run" || a.DistanceM != 10000 || a.DurationS != 3000 {
			t.Errorf("activity %d fields = %+v", i, a)
		}
	}
}

func TestActivityCountsAndEarliestDay(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()

	day, err := s.EarliestDay(ctx)
	if err != nil || day != "" {
		t.Fatalf("empty store: EarliestDay = %q, %v; want \"\", nil", day, err)
	}
	counts, err := s.ActivityCounts(ctx)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: ActivityCounts = %v, %v; want empty", counts, err)
	}

	mustUpsert(t, s, run(1, "2026-12-01"))
	mustUpsert(t, s, run(2, "2026-11-15"))
	strength := run(3, "2026-12-02")
	strength.TypeKey = "strength_training"
	mustUpsert(t, s, strength)

	day, err = s.EarliestDay(ctx)
	if err != nil || day != "2026-11-15" {
		t.Errorf("EarliestDay = %q, %v; want 2026-11-15", day, err)
	}
	counts, err = s.ActivityCounts(ctx)
	if err != nil {
		t.Fatalf("ActivityCounts: %v", err)
	}
	if counts["running"] != 2 || counts["strength_training"] != 1 || len(counts) != 2 {
		t.Errorf("ActivityCounts = %v", counts)
	}
}

func TestDeleteActivitiesNotIn(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	for id, day := range map[int64]string{1: "2026-12-01", 2: "2026-12-02", 3: "2026-12-03", 4: "2026-11-20"} {
		mustUpsert(t, s, run(id, day))
	}
	if err := s.ReplaceSplits(ctx, 3, []store.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}

	for range store.MaxAttempts {
		if _, err := s.RecordFailure(ctx, store.SplitsItem(3), "HTTP 500"); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}

	deleted, err := s.DeleteActivitiesNotIn(ctx, "2026-12-01", "2026-12-03", []int64{1, 2})
	if err != nil {
		t.Fatalf("DeleteActivitiesNotIn: %v", err)
	}
	if deleted != 1 {
		t.Errorf("deleted = %d, want 1", deleted)
	}
	if n, err := s.SkippedItems(ctx); err != nil || n != 0 {
		t.Errorf("SkippedItems after delete = %d, %v; want 0 (failure cleared with the activity)", n, err)
	}
	if splits, err := s.Splits(ctx, 3); err != nil || len(splits) != 0 {
		t.Errorf("splits of deleted activity = %v, %v; want none", splits, err)
	}
	got, err := s.LatestActivities(ctx, 10)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	ids := map[int64]bool{}
	for _, a := range got {
		ids[a.ID] = true
	}
	if len(ids) != 3 || !ids[1] || !ids[2] || !ids[4] {
		t.Errorf("remaining ids = %v, want 1, 2, 4", ids)
	}
}

func TestDeleteActivitiesNotInEmptyKeep(t *testing.T) {
	s := openStore(t)
	mustUpsert(t, s, run(1, "2026-12-01"))
	mustUpsert(t, s, run(2, "2026-12-03"))

	deleted, err := s.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-03", nil)
	if err != nil {
		t.Fatalf("DeleteActivitiesNotIn: %v", err)
	}
	if deleted != 2 {
		t.Errorf("deleted = %d, want 2 (window bounds are inclusive)", deleted)
	}
}

func TestIsRun(t *testing.T) {
	tests := []struct {
		typeKey string
		want    bool
	}{
		{"running", true},
		{"trail_running", true},
		{"treadmill_running", true},
		{"track_running", true},
		{"strength_training", false},
		{"cycling", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := store.IsRun(tt.typeKey); got != tt.want {
			t.Errorf("IsRun(%q) = %v, want %v", tt.typeKey, got, tt.want)
		}
	}
}
