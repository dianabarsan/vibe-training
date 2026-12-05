package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestFailuresSkipAfterThree(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()

	skipped := func() int {
		t.Helper()
		count, err := db.SkippedItems(ctx)
		if err != nil {
			t.Fatalf("SkippedItems: %v", err)
		}
		return count
	}
	for want := 1; want <= 3; want++ {
		got, err := db.RecordFailure(ctx, "splits:1", "HTTP 500")
		if err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
		if got != want {
			t.Errorf("attempts = %d, want %d", got, want)
		}
		if want < 3 && skipped() != 0 {
			t.Errorf("skipped after %d attempts, want not skipped", want)
		}
	}
	if _, err := db.RecordFailure(ctx, "health:sleep:2026-12-01", "HTTP 403"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if got := skipped(); got != 1 {
		t.Errorf("SkippedItems = %d, want 1", got)
	}

	if err := db.ResetSkipped(ctx); err != nil {
		t.Fatalf("ResetSkipped: %v", err)
	}
	if got := skipped(); got != 0 {
		t.Errorf("after reset: SkippedItems = %d, want 0", got)
	}
	got, err := db.RecordFailure(ctx, "splits:1", "HTTP 500")
	if err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if got != store.MaxAttempts {
		t.Errorf("one more failure after reset: attempts = %d, want %d (skipped again)", got, store.MaxAttempts)
	}

	if err := db.ClearFailure(ctx, "splits:1"); err != nil {
		t.Fatalf("ClearFailure: %v", err)
	}
	if got := skipped(); got != 0 {
		t.Errorf("after clear: SkippedItems = %d, want 0", got)
	}
	if got, err := db.RecordFailure(ctx, "splits:1", "HTTP 500"); err != nil || got != 1 {
		t.Errorf("after clear: attempts = %d, %v; want 1", got, err)
	}
	if err := db.ClearFailure(ctx, "never-failed"); err != nil {
		t.Errorf("ClearFailure of unknown item: %v", err)
	}
}

func TestEventsNewestFirst(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	events := []store.Event{
		{At: base, Kind: "failed", Phase: "splits", Item: "splits:1", Attempt: 1, RequestsSoFar: 12, Reason: "HTTP 500"},
		{At: base.Add(2 * time.Minute), Kind: "throttled", Phase: "health", RequestsSoFar: 40, Reason: "rate limited"},
		{At: base.Add(time.Minute + 500*time.Millisecond), Kind: "failed", Phase: "activities", Item: "activities:2026-12", Attempt: 2, RequestsSoFar: 3, Reason: "HTTP 502"},
	}
	for _, event := range events {
		if err := db.LogEvent(ctx, event); err != nil {
			t.Fatalf("LogEvent: %v", err)
		}
	}

	got, err := db.Events(ctx, 2)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	want := []store.Event{events[1], events[2]}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for index := range want {
		if !got[index].At.Equal(want[index].At) {
			t.Errorf("event %d At = %v, want %v", index, got[index].At, want[index].At)
		}
		got[index].At = want[index].At
		if got[index] != want[index] {
			t.Errorf("event %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestEventsEmpty(t *testing.T) {
	db := openStore(t)
	got, err := db.Events(t.Context(), 10)
	if err != nil || len(got) != 0 {
		t.Errorf("Events = %v, %v; want none", got, err)
	}
}

func TestRetryableItems(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	retryable := func(prefix string) []string {
		t.Helper()
		items, err := db.RetryableItems(ctx, prefix)
		if err != nil {
			t.Fatalf("RetryableItems(%q): %v", prefix, err)
		}
		return items
	}
	fail := func(item string, times int) {
		t.Helper()
		for range times {
			if _, err := db.RecordFailure(ctx, item, "HTTP 500"); err != nil {
				t.Fatalf("RecordFailure: %v", err)
			}
		}
	}

	if got := retryable("activities:"); len(got) != 0 {
		t.Errorf("no failures: got %q, want none", got)
	}
	fail("activities:2026-03-01", store.MaxAttempts) // skipped
	fail("activities:2026-05-01", 1)
	fail("activities:2026-04-01", store.MaxAttempts-1)
	fail("daily:2026-01-01", 1) // other prefix
	if got, want := retryable("activities:"), []string{"activities:2026-04-01", "activities:2026-05-01"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q (below MaxAttempts, in order)", got, want)
	}
	if err := db.ResetSkipped(ctx); err != nil {
		t.Fatalf("ResetSkipped: %v", err)
	}
	if got := retryable("activities:"); len(got) != 3 || got[0] != "activities:2026-03-01" {
		t.Errorf("after ResetSkipped: got %q, want the reset item first of 3", got)
	}
	if got := retryable("sleep:"); len(got) != 0 {
		t.Errorf("other kind: got %q, want none", got)
	}
}

func TestClearFailures(t *testing.T) {
	db := openStore(t)
	ctx := t.Context()
	for _, item := range []string{"hrv:2026-05-01", "hrv:2026-02-01", "sleep:2026-01-01"} {
		for range store.MaxAttempts {
			if _, err := db.RecordFailure(ctx, item, "HTTP 500"); err != nil {
				t.Fatalf("RecordFailure: %v", err)
			}
		}
	}

	earliest, err := db.ClearFailures(ctx, "hrv:")
	if err != nil || earliest != "hrv:2026-02-01" {
		t.Errorf("ClearFailures = %q, %v; want hrv:2026-02-01", earliest, err)
	}
	if count, err := db.SkippedItems(ctx); err != nil || count != 1 {
		t.Errorf("SkippedItems = %d, %v; want 1 (the sleep item)", count, err)
	}
	if earliest, err := db.ClearFailures(ctx, "hrv:"); err != nil || earliest != "" {
		t.Errorf("second ClearFailures = %q, %v; want none", earliest, err)
	}
}
