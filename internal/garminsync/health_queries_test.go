package garminsync_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestHealthDaysUpsertAndCount(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	counts, err := garminsync.HealthDayCounts(ctx, database)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: HealthDayCounts = %v, %v; want empty", counts, err)
	}

	writes := []struct {
		kind, day string
	}{
		{garminsync.KindSleep, "2026-12-01"},
		{garminsync.KindSleep, "2026-12-02"},
		{garminsync.KindSleep, "2026-12-02"}, // a refresh of the same day replaces it
		{garminsync.KindHRV, "2026-12-01"},
		{garminsync.KindDaily, "2026-12-01"},
		{garminsync.KindVO2Max, "2026-12-01"},
	}
	for _, write := range writes {
		if err := garminsync.UpsertHealthDay(ctx, database, write.kind, write.day, json.RawMessage(`{"v":1}`)); err != nil {
			t.Fatalf("UpsertHealthDay(%s, %s): %v", write.kind, write.day, err)
		}
	}

	counts, err = garminsync.HealthDayCounts(ctx, database)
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
	if err := garminsync.UpsertHealthDay(t.Context(), database, "steps", "2026-12-01", json.RawMessage(`{}`)); err == nil {
		t.Error("UpsertHealthDay with unknown kind succeeded, want error")
	}
}

func TestRefusedKinds(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	refused := func() map[string]string {
		t.Helper()
		refused, err := garminsync.RefusedKinds(ctx, database)
		if err != nil {
			t.Fatalf("RefusedKinds: %v", err)
		}
		return refused
	}

	if got := refused(); len(got) != 0 {
		t.Errorf("empty store: %v, want none", got)
	}
	for _, step := range []struct{ kind, from string }{
		{garminsync.KindHRV, "2026-01-01"},
		{garminsync.KindSleep, "2026-03-01"},
		{garminsync.KindHRV, "2026-02-01"}, // replaces the earlier day
	} {
		if err := garminsync.SetRefusedFrom(ctx, database, step.kind, step.from); err != nil {
			t.Fatalf("SetRefusedFrom: %v", err)
		}
	}
	if got := refused(); len(got) != 2 || got[garminsync.KindHRV] != "2026-02-01" || got[garminsync.KindSleep] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v", got)
	}
	if err := garminsync.ClearRefused(ctx, database, garminsync.KindHRV); err != nil {
		t.Fatalf("ClearRefused: %v", err)
	}
	if got := refused(); len(got) != 1 || got[garminsync.KindSleep] != "2026-03-01" {
		t.Errorf("after ClearRefused: %v", got)
	}
}

func TestRefuseFromKeepsTheEarlierDay(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for _, day := range []string{"2026-05-01", "2026-03-01", "2026-04-01"} {
		if err := garminsync.RefuseFrom(ctx, database, garminsync.KindHRV, day); err != nil {
			t.Fatalf("RefuseFrom: %v", err)
		}
	}
	got, err := garminsync.RefusedKinds(ctx, database)
	if err != nil || len(got) != 1 || got[garminsync.KindHRV] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v, %v; want hrv from 2026-03-01", got, err)
	}
}

func TestHealthDays(t *testing.T) {
	database := openStore(t)
	for _, day := range []string{"2026-12-03", "2026-12-01", "2026-12-02"} {
		if err := garminsync.UpsertHealthDay(t.Context(), database, garminsync.KindSleep, day, json.RawMessage(`{"d":"`+day+`"}`)); err != nil {
			t.Fatalf("UpsertHealthDay: %v", err)
		}
	}
	if err := garminsync.UpsertHealthDay(t.Context(), database, garminsync.KindHRV, "2026-12-02", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}
	got, err := garminsync.HealthDays(t.Context(), database, garminsync.KindSleep, "2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatalf("HealthDays: %v", err)
	}
	if len(got) != 2 || got[0].Day != "2026-12-01" || string(got[1].Raw) != `{"d":"2026-12-02"}` {
		t.Errorf("HealthDays = %+v", got)
	}
}

func TestHealthQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"UpsertHealthDay": func() error {
				return garminsync.UpsertHealthDay(ctx, database, garminsync.KindSleep, "2026-12-01", []byte("{}"))
			},
			"HealthDayCounts": func() error { _, err := garminsync.HealthDayCounts(ctx, database); return err },
			"RefusedKinds":    func() error { _, err := garminsync.RefusedKinds(ctx, database); return err },
			"SetRefusedFrom":  func() error { return garminsync.SetRefusedFrom(ctx, database, garminsync.KindHRV, "2026-01-01") },
			"ClearRefused":    func() error { return garminsync.ClearRefused(ctx, database, garminsync.KindHRV) },
			"RefuseFrom":      func() error { return garminsync.RefuseFrom(ctx, database, garminsync.KindHRV, "2026-01-01") },
		}
	})
}
