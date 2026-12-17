package garminsync_test

import (
	"context"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestProgressEmptyStore(t *testing.T) {
	database := openStore(t)
	got, err := garminsync.GetProgress(t.Context(), database)
	if err != nil {
		t.Fatalf("GetProgress on empty store: %v", err)
	}
	if got != (garminsync.Progress{}) {
		t.Errorf("empty store: GetProgress = %+v, want zero", got)
	}
}

// progressSteps are saved in turn, each replacing the one before.
var progressSteps = []garminsync.Progress{
	{BackfillFrom: "2025-12-03", ActivitiesDoneTo: "2026-06-01"},
	{
		BackfillFrom:     "2024-12-03",
		ActivitiesDoneTo: "2026-12-05",
		HealthDoneTo:     "2026-12-05",
		LastSyncAt:       time.Date(2026, 12, 4, 9, 30, 0, 123, time.FixedZone("EET", 2*60*60)),
	},
	{
		BackfillFrom:       "2023-12-03",
		ActivitiesDoneTo:   "2024-01-31",
		HealthDoneTo:       "",
		ActivitiesExtendTo: "2024-12-02",
		ActivitiesResumeAt: "2026-12-05",
		HealthExtendTo:     "2024-12-02",
		HealthResumeAt:     "2026-12-04",
		LastSyncAt:         time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		LastSyncEnd:        time.Date(2026, 12, 4, 10, 7, 0, 0, time.UTC),
	},
}

func TestProgressRoundTrip(t *testing.T) {
	database := openStore(t)
	for _, want := range progressSteps {
		if err := garminsync.SetProgress(t.Context(), database, want); err != nil {
			t.Fatalf("SetProgress: %v", err)
		}
		got, err := garminsync.GetProgress(t.Context(), database)
		if err != nil {
			t.Fatalf("GetProgress: %v", err)
		}
		wantSameProgress(t, got, want)
	}
}

// wantSameProgress compares progress, with times compared as instants.
func wantSameProgress(t *testing.T, got, want garminsync.Progress) {
	t.Helper()
	if !got.LastSyncAt.Equal(want.LastSyncAt) || got.LastSyncAt.IsZero() != want.LastSyncAt.IsZero() {
		t.Errorf("LastSyncAt = %v, want %v", got.LastSyncAt, want.LastSyncAt)
	}
	if !got.LastSyncEnd.Equal(want.LastSyncEnd) || got.LastSyncEnd.IsZero() != want.LastSyncEnd.IsZero() {
		t.Errorf("LastSyncEnd = %v, want %v", got.LastSyncEnd, want.LastSyncEnd)
	}
	got.LastSyncAt, got.LastSyncEnd = want.LastSyncAt, want.LastSyncEnd
	if got != want {
		t.Errorf("GetProgress = %+v, want %+v", got, want)
	}
}

func TestProgressQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetProgress": func() error { _, err := garminsync.GetProgress(ctx, database); return err },
			"SetProgress": func() error { return garminsync.SetProgress(ctx, database, garminsync.Progress{}) },
		}
	})
}
