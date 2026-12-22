package health_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/health"
)

func TestUpsertDayAndCounts(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	counts, err := health.GetCountsByType(ctx, database)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: Counts = %v, %v; want empty", counts, err)
	}

	writes := []struct {
		healthType, day string
	}{
		{health.TypeSleep, "2026-12-01"},
		{health.TypeSleep, "2026-12-02"},
		{health.TypeSleep, "2026-12-02"}, // a refresh of the same day replaces it
		{health.TypeHRV, "2026-12-01"},
		{health.TypeDaily, "2026-12-01"},
		{health.TypeVO2Max, "2026-12-01"},
	}
	for _, write := range writes {
		if err := health.UpsertDay(ctx, database, write.healthType, write.day, json.RawMessage(`{"v":1}`)); err != nil {
			t.Fatalf("UpsertDay(%s, %s): %v", write.healthType, write.day, err)
		}
	}

	counts, err = health.GetCountsByType(ctx, database)
	if err != nil {
		t.Fatalf("GetCountsByType: %v", err)
	}
	want := map[string]int{"sleep": 2, "hrv": 1, "daily": 1, "vo2max": 1}
	if len(counts) != len(want) {
		t.Errorf("GetCountsByType = %v, want %v", counts, want)
	}
	for key, count := range want {
		if counts[key] != count {
			t.Errorf("Counts[%s] = %d, want %d", key, counts[key], count)
		}
	}
}

func TestUpsertDayRejectsUnknownType(t *testing.T) {
	database := openStore(t)
	if err := health.UpsertDay(t.Context(), database, "steps", "2026-12-01", json.RawMessage(`{}`)); err == nil {
		t.Error("UpsertDay with unknown type succeeded, want error")
	}
}

func TestGetDays(t *testing.T) {
	database := openStore(t)
	for _, day := range []string{"2026-12-03", "2026-12-01", "2026-12-02"} {
		if err := health.UpsertDay(t.Context(), database, health.TypeSleep, day, json.RawMessage(`{"d":"`+day+`"}`)); err != nil {
			t.Fatalf("UpsertDay: %v", err)
		}
	}
	if err := health.UpsertDay(t.Context(), database, health.TypeHRV, "2026-12-02", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("UpsertDay: %v", err)
	}
	got, err := health.GetDays(t.Context(), database, health.TypeSleep, "2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatalf("GetDays: %v", err)
	}
	if len(got) != 2 || got[0].Day != "2026-12-01" || string(got[1].Raw) != `{"d":"2026-12-02"}` {
		t.Errorf("GetDays = %+v", got)
	}
}

func TestHealthQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"UpsertDay": func() error {
				return health.UpsertDay(ctx, database, health.TypeSleep, "2026-12-01", []byte("{}"))
			},
			"GetCountsByType": func() error { _, err := health.GetCountsByType(ctx, database); return err },
			"HasDay": func() error {
				_, err := health.HasDay(ctx, database, health.TypeHRV, "2026-12-18")
				return err
			},
		}
	})
}

func TestHasDay(t *testing.T) {
	database := openStore(t)
	if err := health.UpsertDay(t.Context(), database, health.TypeHRV, "2026-12-18", []byte("{}")); err != nil {
		t.Fatalf("UpsertDay: %v", err)
	}
	for _, test := range []struct {
		healthType, day string
		want            bool
	}{
		{health.TypeHRV, "2026-12-18", true},
		{health.TypeHRV, "2026-12-17", false},
		{health.TypeSleep, "2026-12-18", false},
	} {
		got, err := health.HasDay(t.Context(), database, test.healthType, test.day)
		if err != nil {
			t.Fatalf("HasDay: %v", err)
		}
		if got != test.want {
			t.Errorf("HasDay(%s, %s) = %v, want %v", test.healthType, test.day, got, test.want)
		}
	}
}
