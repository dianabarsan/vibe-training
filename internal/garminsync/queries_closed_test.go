package garminsync_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

// queryCalls returns one call of each query, by name.
func queryCalls(ctx context.Context, database *db.DB) map[string]func() error {
	return map[string]func() error{
		"UpsertActivity": func() error {
			_, err := garminsync.UpsertActivity(ctx, database, garminsync.Activity{ID: 1})
			return err
		},
		"DeleteActivitiesNotIn": func() error {
			_, err := garminsync.DeleteActivitiesNotIn(ctx, database, "2026-01-01", "2026-12-31", nil)
			return err
		},
		"LatestActivities":  func() error { _, err := garminsync.LatestActivities(ctx, database, 1); return err },
		"ActivityCounts":    func() error { _, err := garminsync.ActivityCounts(ctx, database); return err },
		"ReplaceSplits":     func() error { return garminsync.ReplaceSplits(ctx, database, 1, nil) },
		"Splits":            func() error { _, err := garminsync.Splits(ctx, database, 1); return err },
		"MarkNoSplits":      func() error { return garminsync.MarkNoSplits(ctx, database, 1) },
		"RunsNeedingSplits": func() error { _, err := garminsync.RunsNeedingSplits(ctx, database, 1); return err },
		"SplitCounts":       func() error { _, _, err := garminsync.SplitCounts(ctx, database); return err },
		"UpsertHealthDay": func() error {
			return garminsync.UpsertHealthDay(ctx, database, garminsync.KindSleep, "2026-12-01", []byte("{}"))
		},
		"HealthDayCounts": func() error { _, err := garminsync.HealthDayCounts(ctx, database); return err },
		"GetProgress":     func() error { _, err := garminsync.GetProgress(ctx, database); return err },
		"SetProgress":     func() error { return garminsync.SetProgress(ctx, database, garminsync.Progress{}) },
		"RecordFailure":   func() error { _, err := garminsync.RecordFailure(ctx, database, "x", "y"); return err },
		"ClearFailure":    func() error { return garminsync.ClearFailure(ctx, database, "x") },
		"SkippedItems":    func() error { _, err := garminsync.SkippedItems(ctx, database); return err },
		"StartSync":       func() error { _, err := garminsync.StartSync(ctx, database, "timer", time.Now()); return err },
		"FinishSync":      func() error { return garminsync.FinishSync(ctx, database, 1, garminsync.SyncEnd{}) },
		"OpenSyncs":       func() error { _, err := garminsync.OpenSyncs(ctx, database); return err },
		"Syncs":           func() error { _, err := garminsync.Syncs(ctx, database, 1); return err },
		"RetryableItems":  func() error { _, err := garminsync.RetryableItems(ctx, database, "x:"); return err },
		"ClearFailures":   func() error { _, err := garminsync.ClearFailures(ctx, database, "x:"); return err },
		"RefusedKinds":    func() error { _, err := garminsync.RefusedKinds(ctx, database); return err },
		"SetRefusedFrom":  func() error { return garminsync.SetRefusedFrom(ctx, database, garminsync.KindHRV, "2026-01-01") },
		"ClearRefused":    func() error { return garminsync.ClearRefused(ctx, database, garminsync.KindHRV) },
		"RefuseFrom":      func() error { return garminsync.RefuseFrom(ctx, database, garminsync.KindHRV, "2026-01-01") },
	}
}

// TestQueriesReturnDatabaseErrors checks every query hands back the database's
// own error instead of hiding it or failing some other way.
func TestQueriesReturnDatabaseErrors(t *testing.T) {
	database := openStore(t)
	breakDatabase(t, database)
	for name, call := range queryCalls(t.Context(), database) {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}
