package store_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// openAndClose opens the store at path, runs use on it, then closes it.
func openAndClose(t *testing.T, path string, use func(db *store.Store)) {
	t.Helper()
	db, err := store.Open(t.Context(), path, time.UTC)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	use(db)
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenCreatesFolderAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "folder", "app.db")
	openAndClose(t, path, func(db *store.Store) {
		if _, err := db.UpsertActivity(t.Context(), store.Activity{ID: 1, Day: "2026-12-01", TypeKey: "running"}); err != nil {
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
	openAndClose(t, path, func(db *store.Store) {
		counts, err := db.ActivityCounts(t.Context())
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
			db, err := store.Open(t.Context(), test.path, time.UTC)
			if err == nil {
				_ = db.Close() // the test fails anyway; the close error adds nothing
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
	db, err := store.Open(t.Context(), path, time.UTC)
	if err == nil {
		_ = db.Close() // the test fails anyway; the close error adds nothing
		t.Fatal("Open succeeded, want error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name path %q", err, path)
	}
}

// storeCalls returns one call of each store method, by name.
func storeCalls(ctx context.Context, db *store.Store) map[string]func() error {
	return map[string]func() error{
		"UpsertActivity": func() error { _, err := db.UpsertActivity(ctx, store.Activity{ID: 1}); return err },
		"DeleteActivitiesNotIn": func() error {
			_, err := db.DeleteActivitiesNotIn(ctx, "2026-01-01", "2026-12-31", nil)
			return err
		},
		"LatestActivities":  func() error { _, err := db.LatestActivities(ctx, 1); return err },
		"ActivityCounts":    func() error { _, err := db.ActivityCounts(ctx); return err },
		"ReplaceSplits":     func() error { return db.ReplaceSplits(ctx, 1, nil) },
		"Splits":            func() error { _, err := db.Splits(ctx, 1); return err },
		"MarkNoSplits":      func() error { return db.MarkNoSplits(ctx, 1) },
		"RunsNeedingSplits": func() error { _, err := db.RunsNeedingSplits(ctx, 1); return err },
		"SplitCounts":       func() error { _, _, err := db.SplitCounts(ctx); return err },
		"UpsertHealthDay":   func() error { return db.UpsertHealthDay(ctx, store.KindSleep, "2026-12-01", []byte("{}")) },
		"HealthDayCounts":   func() error { _, err := db.HealthDayCounts(ctx); return err },
		"GetProgress":       func() error { _, err := db.GetProgress(ctx); return err },
		"SetProgress":       func() error { return db.SetProgress(ctx, store.Progress{}) },
		"RecordFailure":     func() error { _, err := db.RecordFailure(ctx, "x", "y"); return err },
		"ClearFailure":      func() error { return db.ClearFailure(ctx, "x") },
		"SkippedItems":      func() error { _, err := db.SkippedItems(ctx); return err },
		"RecordError":       func() error { _, err := db.RecordError(ctx, store.Error{Type: "sync"}); return err },
		"Errors":            func() error { _, err := db.Errors(ctx, "sync", 1); return err },
		"StartSync":         func() error { _, err := db.StartSync(ctx, "timer", time.Now()); return err },
		"FinishSync":        func() error { return db.FinishSync(ctx, 1, store.SyncEnd{}) },
		"OpenSyncs":         func() error { _, err := db.OpenSyncs(ctx); return err },
		"Syncs":             func() error { _, err := db.Syncs(ctx, 1); return err },
		"RetryableItems":    func() error { _, err := db.RetryableItems(ctx, "x:"); return err },
		"ClearFailures":     func() error { _, err := db.ClearFailures(ctx, "x:"); return err },
		"RefusedKinds":      func() error { _, err := db.RefusedKinds(ctx); return err },
		"SetRefusedFrom":    func() error { return db.SetRefusedFrom(ctx, store.KindHRV, "2026-01-01") },
		"ClearRefused":      func() error { return db.ClearRefused(ctx, store.KindHRV) },
		"RefuseFrom":        func() error { return db.RefuseFrom(ctx, store.KindHRV, "2026-01-01") },
	}
}

func TestOperationsFailAfterClose(t *testing.T) {
	var closed *store.Store
	openAndClose(t, filepath.Join(t.TempDir(), "test.db"), func(db *store.Store) { closed = db })
	for name, call := range storeCalls(t.Context(), closed) {
		if err := call(); err == nil {
			t.Errorf("%s on closed store succeeded, want error", name)
		}
	}
}
