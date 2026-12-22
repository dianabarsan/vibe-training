package garminsync_test

import (
	"context"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
)

func TestGetRefusedHealthTypes(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	refused := func() map[string]string {
		t.Helper()
		refused, err := garminsync.GetRefusedHealthTypes(ctx, database)
		if err != nil {
			t.Fatalf("GetRefusedHealthTypes: %v", err)
		}
		return refused
	}

	if got := refused(); len(got) != 0 {
		t.Errorf("empty store: %v, want none", got)
	}
	for _, step := range []struct{ healthType, from string }{
		{health.TypeHRV, "2026-01-01"},
		{health.TypeSleep, "2026-03-01"},
		{health.TypeHRV, "2026-02-01"}, // replaces the earlier day
	} {
		if err := garminsync.SetRefusedFrom(ctx, database, step.healthType, step.from); err != nil {
			t.Fatalf("SetRefusedFrom: %v", err)
		}
	}
	if got := refused(); len(got) != 2 || got[health.TypeHRV] != "2026-02-01" || got[health.TypeSleep] != "2026-03-01" {
		t.Errorf("GetRefusedHealthTypes = %v", got)
	}
	if err := garminsync.DeleteRefused(ctx, database, health.TypeHRV); err != nil {
		t.Fatalf("DeleteRefused: %v", err)
	}
	if got := refused(); len(got) != 1 || got[health.TypeSleep] != "2026-03-01" {
		t.Errorf("after DeleteRefused: %v", got)
	}
}

func TestRefuseFromKeepsTheEarlierDay(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for _, day := range []string{"2026-05-01", "2026-03-01", "2026-04-01"} {
		if err := garminsync.RefuseFrom(ctx, database, health.TypeHRV, day); err != nil {
			t.Fatalf("RefuseFrom: %v", err)
		}
	}
	got, err := garminsync.GetRefusedHealthTypes(ctx, database)
	if err != nil || len(got) != 1 || got[health.TypeHRV] != "2026-03-01" {
		t.Errorf("GetRefusedHealthTypes = %v, %v; want hrv from 2026-03-01", got, err)
	}
}

func TestRefusedHealthTypesQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetRefusedHealthTypes": func() error { _, err := garminsync.GetRefusedHealthTypes(ctx, database); return err },
			"SetRefusedFrom":        func() error { return garminsync.SetRefusedFrom(ctx, database, health.TypeHRV, "2026-01-01") },
			"DeleteRefused":         func() error { return garminsync.DeleteRefused(ctx, database, health.TypeHRV) },
			"RefuseFrom":            func() error { return garminsync.RefuseFrom(ctx, database, health.TypeHRV, "2026-01-01") },
		}
	})
}
