package garminsync_test

import (
	"context"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func startSync(t *testing.T, database *db.DB, trigger string, at time.Time) int64 {
	t.Helper()
	id, err := garminsync.StartSync(t.Context(), database, trigger, at)
	if err != nil {
		t.Fatalf("StartSync: %v", err)
	}
	return id
}

func listSyncs(t *testing.T, database *db.DB, limit int) []garminsync.Sync {
	t.Helper()
	got, err := garminsync.GetSyncs(t.Context(), database, limit)
	if err != nil {
		t.Fatalf("GetSyncs(%d): %v", limit, err)
	}
	return got
}

func TestStartAndFinishSync(t *testing.T) {
	database := openStore(t)
	started := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	id := startSync(t, database, "timer", started)

	open, err := garminsync.GetOpenSyncs(t.Context(), database)
	if err != nil || len(open) != 1 || open[0] != id {
		t.Fatalf("GetOpenSyncs = %v, %v; want [%d]", open, err, id)
	}
	errorID := recordError(t, database, errorlog.Error{At: started, Type: "sync", Code: "failed"})
	end := garminsync.SyncEnd{
		EndedAt:    started.Add(1500 * time.Millisecond),
		FromDay:    "2026-12-01",
		ToDay:      "2026-12-08",
		Outcome:    "failed",
		Activities: 3,
		HealthDays: 14,
		Splits:     2,
		ErrorID:    errorID,
	}
	if err := garminsync.FinishSync(t.Context(), database, id, end); err != nil {
		t.Fatalf("FinishSync: %v", err)
	}

	if open, err := garminsync.GetOpenSyncs(t.Context(), database); err != nil || len(open) != 0 {
		t.Errorf("GetOpenSyncs after finish = %v, %v; want none", open, err)
	}
	got := listSyncs(t, database, 10)
	if len(got) != 1 {
		t.Fatalf("GetSyncs = %+v, want one", got)
	}
	want := garminsync.Sync{
		ID:         id,
		StartedAt:  started,
		EndedAt:    end.EndedAt,
		Trigger:    "timer",
		FromDay:    end.FromDay,
		ToDay:      end.ToDay,
		Outcome:    end.Outcome,
		Activities: 3,
		HealthDays: 14,
		Splits:     2,
		ErrorID:    errorID,
	}
	if !got[0].StartedAt.Equal(started) || !got[0].EndedAt.Equal(end.EndedAt) {
		t.Errorf("times = %v..%v, want %v..%v", got[0].StartedAt, got[0].EndedAt, started, end.EndedAt)
	}
	got[0].StartedAt, got[0].EndedAt = want.StartedAt, want.EndedAt
	if got[0] != want {
		t.Errorf("Sync = %+v, want %+v", got[0], want)
	}
}

func TestOpenSyncReadsWithoutEnd(t *testing.T) {
	database := openStore(t)
	startSync(t, database, "manual", time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC))
	got := listSyncs(t, database, 10)
	if len(got) != 1 || !got[0].EndedAt.IsZero() || got[0].ErrorID != 0 || got[0].Trigger != "manual" {
		t.Errorf("GetSyncs = %+v, want one open sync with no end and no error", got)
	}
}

func TestGetSyncsNewestFirst(t *testing.T) {
	database := openStore(t)
	base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	first := startSync(t, database, "timer", base)
	second := startSync(t, database, "manual", base.Add(time.Hour))
	got := listSyncs(t, database, 10)
	if len(got) != 2 || got[0].ID != second || got[1].ID != first {
		t.Fatalf("GetSyncs = %+v, want ids [%d %d]", got, second, first)
	}
	if got := listSyncs(t, database, 1); len(got) != 1 || got[0].ID != second {
		t.Errorf("GetSyncs(1) = %+v, want only the newest", got)
	}
	if _, err := garminsync.GetSyncs(t.Context(), database, 0); err == nil {
		t.Error("GetSyncs with limit 0 succeeded, want error")
	}
}

func TestFinishUnknownSyncFails(t *testing.T) {
	database := openStore(t)
	if err := garminsync.FinishSync(t.Context(), database, 99, garminsync.SyncEnd{EndedAt: time.Now()}); err == nil {
		t.Error("FinishSync of unknown id succeeded, want error")
	}
}

func TestGetLastSyncIsTheNewestAndOpenHasNoOutcome(t *testing.T) {
	database := openStore(t)
	if last, err := garminsync.GetLastSync(t.Context(), database); err != nil || last.ID != 0 {
		t.Fatalf("GetLastSync with no syncs = %+v, %v; want zero", last, err)
	}
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	first := startSync(t, database, "timer", at)
	if err := garminsync.FinishSync(t.Context(), database, first, garminsync.SyncEnd{EndedAt: at.Add(time.Second), Outcome: "done"}); err != nil {
		t.Fatalf("FinishSync: %v", err)
	}
	second := startSync(t, database, "refresh", at.Add(time.Hour))

	last, err := garminsync.GetLastSync(t.Context(), database)
	if err != nil || last.ID != second || last.Outcome != "" {
		t.Errorf("GetLastSync = %+v, %v; want the open sync %d without an outcome", last, err, second)
	}
}

func TestSyncsQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"StartSync":    func() error { _, err := garminsync.StartSync(ctx, database, "timer", time.Now()); return err },
			"FinishSync":   func() error { return garminsync.FinishSync(ctx, database, 1, garminsync.SyncEnd{}) },
			"GetOpenSyncs": func() error { _, err := garminsync.GetOpenSyncs(ctx, database); return err },
			"GetSyncs":     func() error { _, err := garminsync.GetSyncs(ctx, database, 1); return err },
		}
	})
}
