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
		healthType, day string
	}{
		{garminsync.TypeSleep, "2026-12-01"},
		{garminsync.TypeSleep, "2026-12-02"},
		{garminsync.TypeSleep, "2026-12-02"}, // a refresh of the same day replaces it
		{garminsync.TypeHRV, "2026-12-01"},
		{garminsync.TypeDaily, "2026-12-01"},
		{garminsync.TypeVO2Max, "2026-12-01"},
	}
	for _, write := range writes {
		if err := garminsync.UpsertHealthDay(ctx, database, write.healthType, write.day, json.RawMessage(`{"v":1}`)); err != nil {
			t.Fatalf("UpsertHealthDay(%s, %s): %v", write.healthType, write.day, err)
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

func TestUpsertHealthDayRejectsUnknownType(t *testing.T) {
	database := openStore(t)
	if err := garminsync.UpsertHealthDay(t.Context(), database, "steps", "2026-12-01", json.RawMessage(`{}`)); err == nil {
		t.Error("UpsertHealthDay with unknown type succeeded, want error")
	}
}

func TestHealthDays(t *testing.T) {
	database := openStore(t)
	for _, day := range []string{"2026-12-03", "2026-12-01", "2026-12-02"} {
		if err := garminsync.UpsertHealthDay(t.Context(), database, garminsync.TypeSleep, day, json.RawMessage(`{"d":"`+day+`"}`)); err != nil {
			t.Fatalf("UpsertHealthDay: %v", err)
		}
	}
	if err := garminsync.UpsertHealthDay(t.Context(), database, garminsync.TypeHRV, "2026-12-02", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}
	got, err := garminsync.HealthDays(t.Context(), database, garminsync.TypeSleep, "2026-12-01", "2026-12-02")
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
				return garminsync.UpsertHealthDay(ctx, database, garminsync.TypeSleep, "2026-12-01", []byte("{}"))
			},
			"HealthDayCounts": func() error { _, err := garminsync.HealthDayCounts(ctx, database); return err },
		}
	})
}
