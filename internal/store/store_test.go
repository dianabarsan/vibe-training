package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// openStore opens a fresh store in a temporary folder and closes it after the test.
func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

func TestOpenCreatesFolderAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "folder", "app.db")

	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := s.UpsertActivity(t.Context(), store.Activity{ID: 1, Day: "2026-12-01", TypeKey: "running"}); err != nil {
		t.Fatalf("UpsertActivity after migrate: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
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

	s, err = store.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	counts, err := s.ActivityCounts(t.Context())
	if err != nil {
		t.Fatalf("ActivityCounts: %v", err)
	}
	if counts["running"] != 1 {
		t.Errorf("data lost on reopen: counts = %v", counts)
	}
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := store.Open(t.Context(), tt.path)
			if err == nil {
				_ = s.Close() // the test fails anyway; the close error adds nothing
				t.Fatal("Open succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.path) {
				t.Errorf("error %q does not name path %q", err, tt.path)
			}
		})
	}
}

func TestOpenRejectsQuestionMarkInPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a?b.db")
	s, err := store.Open(t.Context(), path)
	if err == nil {
		_ = s.Close() // the test fails anyway; the close error adds nothing
		t.Fatal("Open succeeded, want error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name path %q", err, path)
	}
}

func TestOperationsFailAfterClose(t *testing.T) {
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ctx := t.Context()
	calls := map[string]func() error{
		"UpsertActivity": func() error { _, err := s.UpsertActivity(ctx, store.Activity{ID: 1}); return err },
		"DeleteActivitiesNotIn": func() error {
			_, err := s.DeleteActivitiesNotIn(ctx, "2026-01-01", "2026-12-31", nil)
			return err
		},
		"LatestActivities":  func() error { _, err := s.LatestActivities(ctx, 1); return err },
		"ActivityCounts":    func() error { _, err := s.ActivityCounts(ctx); return err },
		"EarliestDay":       func() error { _, err := s.EarliestDay(ctx); return err },
		"ReplaceSplits":     func() error { return s.ReplaceSplits(ctx, 1, nil) },
		"Splits":            func() error { _, err := s.Splits(ctx, 1); return err },
		"MarkNoSplits":      func() error { return s.MarkNoSplits(ctx, 1) },
		"RunsNeedingSplits": func() error { _, err := s.RunsNeedingSplits(ctx, 1); return err },
		"SplitCounts":       func() error { _, _, err := s.SplitCounts(ctx); return err },
		"UpsertHealthDay":   func() error { return s.UpsertHealthDay(ctx, store.KindSleep, "2026-12-01", []byte("{}")) },
		"HealthDayCounts":   func() error { _, err := s.HealthDayCounts(ctx); return err },
		"GetProgress":       func() error { _, err := s.GetProgress(ctx); return err },
		"SetProgress":       func() error { return s.SetProgress(ctx, store.Progress{}) },
		"RecordFailure":     func() error { _, err := s.RecordFailure(ctx, "x", "y"); return err },
		"ClearFailure":      func() error { return s.ClearFailure(ctx, "x") },
		"SkippedItems":      func() error { _, err := s.SkippedItems(ctx); return err },
		"ResetSkipped":      func() error { return s.ResetSkipped(ctx) },
		"RetryableItems":    func() error { _, err := s.RetryableItems(ctx, "x:"); return err },
		"ClearFailures":     func() error { _, err := s.ClearFailures(ctx, "x:"); return err },
		"RefusedKinds":      func() error { _, err := s.RefusedKinds(ctx); return err },
		"SetRefusedFrom":    func() error { return s.SetRefusedFrom(ctx, store.KindHRV, "2026-01-01") },
		"ClearRefused":      func() error { return s.ClearRefused(ctx, store.KindHRV) },
		"RefuseFrom":        func() error { return s.RefuseFrom(ctx, store.KindHRV, "2026-01-01") },
		"LogEvent":          func() error { return s.LogEvent(ctx, store.Event{}) },
		"Events":            func() error { _, err := s.Events(ctx, 1); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s on closed store succeeded, want error", name)
		}
	}
}
