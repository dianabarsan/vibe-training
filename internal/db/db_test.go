package db_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// openAndClose opens the store at path, runs use on it, then closes it.
func openAndClose(t *testing.T, path string, use func(database *db.DB)) {
	t.Helper()
	database, err := db.Open(t.Context(), path, time.UTC)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	use(database)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenCreatesFolderAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "folder", "app.db")
	openAndClose(t, path, func(database *db.DB) {
		if _, err := database.UpsertActivity(t.Context(), db.Activity{ID: 1, Day: "2026-12-01", TypeKey: "running"}); err != nil {
			t.Fatalf("UpsertActivity after migrate: %v", err)
		}
	})
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat folder: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("folder mode = %o, want 700", perm)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file missing: %v", err)
	}
	openAndClose(t, path, func(database *db.DB) {
		counts, err := database.ActivityCounts(t.Context())
		if err != nil {
			t.Fatalf("ActivityCounts: %v", err)
		}
		if counts["running"] != 1 {
			t.Errorf("data lost on reopen: counts = %v", counts)
		}
	})
}

func TestOpenUnwritableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	tests := []struct {
		name string
		path string
	}{
		{"file in read-only folder", filepath.Join(locked, "app.db")},
		{"subfolder of read-only folder", filepath.Join(locked, "sub", "app.db")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database, err := db.Open(t.Context(), test.path, time.UTC)
			if err == nil {
				_ = database.Close() // the test fails anyway; the close error adds nothing
				t.Fatal("Open succeeded, want error")
			}
			if !strings.Contains(err.Error(), test.path) {
				t.Errorf("error %q does not name path %q", err, test.path)
			}
		})
	}
}

func TestOpenRejectsQuestionMarkInPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a?b.db")
	database, err := db.Open(t.Context(), path, time.UTC)
	if err == nil {
		_ = database.Close() // the test fails anyway; the close error adds nothing
		t.Fatal("Open succeeded, want error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name path %q", err, path)
	}
}

// storeCalls returns one call of each store method, by name.
func storeCalls(ctx context.Context, database *db.DB) map[string]func() error {
	return map[string]func() error{
		"UpsertActivity": func() error { _, err := database.UpsertActivity(ctx, db.Activity{ID: 1}); return err },
		"DeleteActivitiesNotIn": func() error {
			_, err := database.DeleteActivitiesNotIn(ctx, "2026-01-01", "2026-12-31", nil)
			return err
		},
		"LatestActivities":  func() error { _, err := database.LatestActivities(ctx, 1); return err },
		"ActivityCounts":    func() error { _, err := database.ActivityCounts(ctx); return err },
		"ReplaceSplits":     func() error { return database.ReplaceSplits(ctx, 1, nil) },
		"Splits":            func() error { _, err := database.Splits(ctx, 1); return err },
		"MarkNoSplits":      func() error { return database.MarkNoSplits(ctx, 1) },
		"RunsNeedingSplits": func() error { _, err := database.RunsNeedingSplits(ctx, 1); return err },
		"SplitCounts":       func() error { _, _, err := database.SplitCounts(ctx); return err },
		"UpsertHealthDay":   func() error { return database.UpsertHealthDay(ctx, db.KindSleep, "2026-12-01", []byte("{}")) },
		"HealthDayCounts":   func() error { _, err := database.HealthDayCounts(ctx); return err },
		"GetProgress":       func() error { _, err := database.GetProgress(ctx); return err },
		"SetProgress":       func() error { return database.SetProgress(ctx, db.Progress{}) },
		"RecordFailure":     func() error { _, err := database.RecordFailure(ctx, "x", "y"); return err },
		"ClearFailure":      func() error { return database.ClearFailure(ctx, "x") },
		"SkippedItems":      func() error { _, err := database.SkippedItems(ctx); return err },
		"RecordError":       func() error { _, err := database.RecordError(ctx, db.Error{Type: "sync"}); return err },
		"Errors":            func() error { _, err := database.Errors(ctx, "sync", 1); return err },
		"StartSync":         func() error { _, err := database.StartSync(ctx, "timer", time.Now()); return err },
		"FinishSync":        func() error { return database.FinishSync(ctx, 1, db.SyncEnd{}) },
		"OpenSyncs":         func() error { _, err := database.OpenSyncs(ctx); return err },
		"Syncs":             func() error { _, err := database.Syncs(ctx, 1); return err },
		"RetryableItems":    func() error { _, err := database.RetryableItems(ctx, "x:"); return err },
		"ClearFailures":     func() error { _, err := database.ClearFailures(ctx, "x:"); return err },
		"RefusedKinds":      func() error { _, err := database.RefusedKinds(ctx); return err },
		"SetRefusedFrom":    func() error { return database.SetRefusedFrom(ctx, db.KindHRV, "2026-01-01") },
		"ClearRefused":      func() error { return database.ClearRefused(ctx, db.KindHRV) },
		"RefuseFrom":        func() error { return database.RefuseFrom(ctx, db.KindHRV, "2026-01-01") },
	}
}

func TestOperationsFailAfterClose(t *testing.T) {
	var closed *db.DB
	openAndClose(t, filepath.Join(t.TempDir(), "test.db"), func(database *db.DB) { closed = database })
	for name, call := range storeCalls(t.Context(), closed) {
		if err := call(); err == nil {
			t.Errorf("%s on closed store succeeded, want error", name)
		}
	}
}
