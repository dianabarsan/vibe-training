package db_test

import (
	"encoding/json"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestHealthDaysUpsertAndCount(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	counts, err := database.HealthDayCounts(ctx)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: HealthDayCounts = %v, %v; want empty", counts, err)
	}

	writes := []struct {
		kind, day string
	}{
		{db.KindSleep, "2026-12-01"},
		{db.KindSleep, "2026-12-02"},
		{db.KindSleep, "2026-12-02"}, // a refresh of the same day replaces it
		{db.KindHRV, "2026-12-01"},
		{db.KindDaily, "2026-12-01"},
		{db.KindVO2Max, "2026-12-01"},
	}
	for _, write := range writes {
		if err := database.UpsertHealthDay(ctx, write.kind, write.day, json.RawMessage(`{"v":1}`)); err != nil {
			t.Fatalf("UpsertHealthDay(%s, %s): %v", write.kind, write.day, err)
		}
	}

	counts, err = database.HealthDayCounts(ctx)
	if err != nil {
		t.Fatalf("HealthDayCounts: %v", err)
	}
	want := map[string]int{"sleep": 2, "hrv": 1, "daily": 1, "vo2max": 1}
	if len(counts) != len(want) {
		t.Errorf("HealthDayCounts = %v, want %v", counts, want)
	}
	for key, count := range want {
		if counts[key] != count {
			t.Errorf("HealthDayCounts[%s] = %d, want %d", key, counts[key], count)
		}
	}
}

func TestUpsertHealthDayRejectsUnknownKind(t *testing.T) {
	database := openStore(t)
	if err := database.UpsertHealthDay(t.Context(), "steps", "2026-12-01", json.RawMessage(`{}`)); err == nil {
		t.Error("UpsertHealthDay with unknown kind succeeded, want error")
	}
}

func TestRefusedKinds(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	refused := func() map[string]string {
		t.Helper()
		refused, err := database.RefusedKinds(ctx)
		if err != nil {
			t.Fatalf("RefusedKinds: %v", err)
		}
		return refused
	}

	if got := refused(); len(got) != 0 {
		t.Errorf("empty store: %v, want none", got)
	}
	for _, step := range []struct{ kind, from string }{
		{db.KindHRV, "2026-01-01"},
		{db.KindSleep, "2026-03-01"},
		{db.KindHRV, "2026-02-01"}, // replaces the earlier day
	} {
		if err := database.SetRefusedFrom(ctx, step.kind, step.from); err != nil {
			t.Fatalf("SetRefusedFrom: %v", err)
		}
	}
	if got := refused(); len(got) != 2 || got[db.KindHRV] != "2026-02-01" || got[db.KindSleep] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v", got)
	}
	if err := database.ClearRefused(ctx, db.KindHRV); err != nil {
		t.Fatalf("ClearRefused: %v", err)
	}
	if got := refused(); len(got) != 1 || got[db.KindSleep] != "2026-03-01" {
		t.Errorf("after ClearRefused: %v", got)
	}
}

func TestRefuseFromKeepsTheEarlierDay(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for _, day := range []string{"2026-05-01", "2026-03-01", "2026-04-01"} {
		if err := database.RefuseFrom(ctx, db.KindHRV, day); err != nil {
			t.Fatalf("RefuseFrom: %v", err)
		}
	}
	got, err := database.RefusedKinds(ctx)
	if err != nil || len(got) != 1 || got[db.KindHRV] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v, %v; want hrv from 2026-03-01", got, err)
	}
}
