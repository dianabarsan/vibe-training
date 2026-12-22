package garminsync_test

import (
	"context"
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

// skippedItems returns how many items the store has skipped.
func skippedItems(t *testing.T, database *db.DB) int {
	t.Helper()
	count, err := garminsync.GetSkippedItemCount(t.Context(), database)
	if err != nil {
		t.Fatalf("GetSkippedItemCount: %v", err)
	}
	return count
}

// recordFailure records a failure of item and returns its attempts.
func recordFailure(t *testing.T, database *db.DB, item string) int {
	t.Helper()
	attempts, err := garminsync.RecordFailure(t.Context(), database, item, "HTTP 500")
	if err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	return attempts
}

// skippedSplits1 fails splits:1 MaxAttempts times, so it is skipped.
func skippedSplits1(t *testing.T) *db.DB {
	t.Helper()
	database := openStore(t)
	for range garminsync.MaxAttempts {
		recordFailure(t, database, "splits:1")
	}
	return database
}

func TestFailuresSkipAfterThree(t *testing.T) {
	database := openStore(t)
	for want := 1; want <= 3; want++ {
		if got := recordFailure(t, database, "splits:1"); got != want {
			t.Errorf("attempts = %d, want %d", got, want)
		}
		if want < 3 && skippedItems(t, database) != 0 {
			t.Errorf("skipped after %d attempts, want not skipped", want)
		}
	}
	if _, err := garminsync.RecordFailure(t.Context(), database, "health:sleep:2026-12-01", "HTTP 403"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if got := skippedItems(t, database); got != 1 {
		t.Errorf("GetSkippedItemCount = %d, want 1", got)
	}
}

func TestDeleteFailureForgetsAttempts(t *testing.T) {
	database := skippedSplits1(t)
	ctx := t.Context()
	if err := garminsync.DeleteFailure(ctx, database, "splits:1"); err != nil {
		t.Fatalf("DeleteFailure: %v", err)
	}
	if got := skippedItems(t, database); got != 0 {
		t.Errorf("after clear: SkippedItems = %d, want 0", got)
	}
	if got, err := garminsync.RecordFailure(ctx, database, "splits:1", "HTTP 500"); err != nil || got != 1 {
		t.Errorf("after clear: attempts = %d, %v; want 1", got, err)
	}
	if err := garminsync.DeleteFailure(ctx, database, "never-failed"); err != nil {
		t.Errorf("DeleteFailure of unknown item: %v", err)
	}
}

func TestGetRetryableItems(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	retryable := func(prefix string) []string {
		t.Helper()
		items, err := garminsync.GetRetryableItems(ctx, database, prefix)
		if err != nil {
			t.Fatalf("GetRetryableItems(%q): %v", prefix, err)
		}
		return items
	}
	fail := func(item string, times int) {
		t.Helper()
		for range times {
			if _, err := garminsync.RecordFailure(ctx, database, item, "HTTP 500"); err != nil {
				t.Fatalf("RecordFailure: %v", err)
			}
		}
	}

	if got := retryable("activities:"); len(got) != 0 {
		t.Errorf("no failures: got %q, want none", got)
	}
	fail("activities:2026-03-01", garminsync.MaxAttempts) // skipped
	fail("activities:2026-05-01", 1)
	fail("activities:2026-04-01", garminsync.MaxAttempts-1)
	fail("daily:2026-01-01", 1) // other prefix
	if got, want := retryable("activities:"), []string{"activities:2026-04-01", "activities:2026-05-01"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q (below MaxAttempts, in order)", got, want)
	}
	if got := retryable("sleep:"); len(got) != 0 {
		t.Errorf("other type: got %q, want none", got)
	}
}

func TestDeleteFailures(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for _, item := range []string{"hrv:2026-05-01", "hrv:2026-02-01", "sleep:2026-01-01"} {
		for range garminsync.MaxAttempts {
			if _, err := garminsync.RecordFailure(ctx, database, item, "HTTP 500"); err != nil {
				t.Fatalf("RecordFailure: %v", err)
			}
		}
	}

	earliest, err := garminsync.DeleteFailures(ctx, database, "hrv:")
	if err != nil || earliest != "hrv:2026-02-01" {
		t.Errorf("DeleteFailures = %q, %v; want hrv:2026-02-01", earliest, err)
	}
	if count, err := garminsync.GetSkippedItemCount(ctx, database); err != nil || count != 1 {
		t.Errorf("GetSkippedItemCount = %d, %v; want 1 (the sleep item)", count, err)
	}
	if earliest, err := garminsync.DeleteFailures(ctx, database, "hrv:"); err != nil || earliest != "" {
		t.Errorf("second DeleteFailures = %q, %v; want none", earliest, err)
	}
}

func TestGetGivenUpSplits(t *testing.T) {
	database := openStore(t)
	giveUpSplits(t, database, 1)
	if _, err := garminsync.RecordFailure(t.Context(), database, garminsync.SplitsItem(2), "HTTP 500"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	for range garminsync.MaxAttempts {
		if _, err := garminsync.RecordFailure(t.Context(), database, "activities:2026-12-01", "HTTP 500"); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}

	if ids, err := garminsync.GetGivenUpSplits(t.Context(), database); err != nil || !slices.Equal(ids, []int64{1}) {
		t.Errorf("GetGivenUpSplits = %v, %v; want [1]", ids, err)
	}
}

func TestSyncLogQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"RecordFailure":       func() error { _, err := garminsync.RecordFailure(ctx, database, "x", "y"); return err },
			"DeleteFailure":       func() error { return garminsync.DeleteFailure(ctx, database, "x") },
			"GetGivenUpSplits":    func() error { _, err := garminsync.GetGivenUpSplits(ctx, database); return err },
			"GetSkippedItemCount": func() error { _, err := garminsync.GetSkippedItemCount(ctx, database); return err },
			"GetRetryableItems":   func() error { _, err := garminsync.GetRetryableItems(ctx, database, "x:"); return err },
			"DeleteFailures":      func() error { _, err := garminsync.DeleteFailures(ctx, database, "x:"); return err },
		}
	})
}
