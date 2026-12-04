package store_test

import (
	"encoding/json"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestHealthDaysUpsertAndCount(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()

	counts, err := s.HealthDayCounts(ctx)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: HealthDayCounts = %v, %v; want empty", counts, err)
	}

	writes := []struct {
		kind, day string
	}{
		{store.KindSleep, "2026-12-01"},
		{store.KindSleep, "2026-12-02"},
		{store.KindSleep, "2026-12-02"}, // a refresh of the same day replaces it
		{store.KindHRV, "2026-12-01"},
		{store.KindDaily, "2026-12-01"},
		{store.KindVO2Max, "2026-12-01"},
	}
	for _, w := range writes {
		if err := s.UpsertHealthDay(ctx, w.kind, w.day, json.RawMessage(`{"v":1}`)); err != nil {
			t.Fatalf("UpsertHealthDay(%s, %s): %v", w.kind, w.day, err)
		}
	}

	counts, err = s.HealthDayCounts(ctx)
	if err != nil {
		t.Fatalf("HealthDayCounts: %v", err)
	}
	want := map[string]int{"sleep": 2, "hrv": 1, "daily": 1, "vo2max": 1}
	if len(counts) != len(want) {
		t.Errorf("HealthDayCounts = %v, want %v", counts, want)
	}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("HealthDayCounts[%s] = %d, want %d", k, counts[k], n)
		}
	}
}

func TestUpsertHealthDayRejectsUnknownKind(t *testing.T) {
	s := openStore(t)
	if err := s.UpsertHealthDay(t.Context(), "steps", "2026-12-01", json.RawMessage(`{}`)); err == nil {
		t.Error("UpsertHealthDay with unknown kind succeeded, want error")
	}
}

func TestRefusedKinds(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	refused := func() map[string]string {
		t.Helper()
		m, err := s.RefusedKinds(ctx)
		if err != nil {
			t.Fatalf("RefusedKinds: %v", err)
		}
		return m
	}

	if got := refused(); len(got) != 0 {
		t.Errorf("empty store: %v, want none", got)
	}
	for _, step := range []struct{ kind, from string }{
		{store.KindHRV, "2026-01-01"},
		{store.KindSleep, "2026-03-01"},
		{store.KindHRV, "2026-02-01"}, // replaces the earlier day
	} {
		if err := s.SetRefusedFrom(ctx, step.kind, step.from); err != nil {
			t.Fatalf("SetRefusedFrom: %v", err)
		}
	}
	if got := refused(); len(got) != 2 || got[store.KindHRV] != "2026-02-01" || got[store.KindSleep] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v", got)
	}
	if err := s.ClearRefused(ctx, store.KindHRV); err != nil {
		t.Fatalf("ClearRefused: %v", err)
	}
	if got := refused(); len(got) != 1 || got[store.KindSleep] != "2026-03-01" {
		t.Errorf("after ClearRefused: %v", got)
	}
}

func TestRefuseFromKeepsTheEarlierDay(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	for _, day := range []string{"2026-05-01", "2026-03-01", "2026-04-01"} {
		if err := s.RefuseFrom(ctx, store.KindHRV, day); err != nil {
			t.Fatalf("RefuseFrom: %v", err)
		}
	}
	got, err := s.RefusedKinds(ctx)
	if err != nil || len(got) != 1 || got[store.KindHRV] != "2026-03-01" {
		t.Errorf("RefusedKinds = %v, %v; want hrv from 2026-03-01", got, err)
	}
}
