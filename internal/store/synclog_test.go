package store_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestFailuresSkipAfterThree(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()

	skipped := func() int {
		t.Helper()
		n, err := s.SkippedItems(ctx)
		if err != nil {
			t.Fatalf("SkippedItems: %v", err)
		}
		return n
	}
	for want := 1; want <= 3; want++ {
		got, err := s.RecordFailure(ctx, "splits:1", "HTTP 500")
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
	if _, err := s.RecordFailure(ctx, "health:sleep:2026-12-01", "HTTP 403"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if got := skipped(); got != 1 {
		t.Errorf("SkippedItems = %d, want 1", got)
	}

	if err := s.ResetSkipped(ctx); err != nil {
		t.Fatalf("ResetSkipped: %v", err)
	}
	if got := skipped(); got != 0 {
		t.Errorf("after reset: SkippedItems = %d, want 0", got)
	}
	got, err := s.RecordFailure(ctx, "splits:1", "HTTP 500")
	if err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if got != store.MaxAttempts {
		t.Errorf("one more failure after reset: attempts = %d, want %d (skipped again)", got, store.MaxAttempts)
	}

	if err := s.ClearFailure(ctx, "splits:1"); err != nil {
		t.Fatalf("ClearFailure: %v", err)
	}
	if got := skipped(); got != 0 {
		t.Errorf("after clear: SkippedItems = %d, want 0", got)
	}
	if got, err := s.RecordFailure(ctx, "splits:1", "HTTP 500"); err != nil || got != 1 {
		t.Errorf("after clear: attempts = %d, %v; want 1", got, err)
	}
	if err := s.ClearFailure(ctx, "never-failed"); err != nil {
		t.Errorf("ClearFailure of unknown item: %v", err)
	}
}

func TestEventsNewestFirst(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	events := []store.Event{
		{At: base, Kind: "failed", Phase: "splits", Item: "splits:1", Attempt: 1, RequestsSoFar: 12, Reason: "HTTP 500"},
		{At: base.Add(2 * time.Minute), Kind: "throttled", Phase: "health", RequestsSoFar: 40, Reason: "rate limited"},
		{At: base.Add(time.Minute + 500*time.Millisecond), Kind: "failed", Phase: "activities", Item: "activities:2026-12", Attempt: 2, RequestsSoFar: 3, Reason: "HTTP 502"},
	}
	for _, e := range events {
		if err := s.LogEvent(ctx, e); err != nil {
			t.Fatalf("LogEvent: %v", err)
		}
	}

	got, err := s.Events(ctx, 2)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	want := []store.Event{events[1], events[2]}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].At.Equal(want[i].At) {
			t.Errorf("event %d At = %v, want %v", i, got[i].At, want[i].At)
		}
		got[i].At = want[i].At
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestEventsEmpty(t *testing.T) {
	s := openStore(t)
	got, err := s.Events(t.Context(), 10)
	if err != nil || len(got) != 0 {
		t.Errorf("Events = %v, %v; want none", got, err)
	}
}

func TestEarliestRetryableItem(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()
	earliest := func(prefix string) string {
		t.Helper()
		item, err := s.EarliestRetryableItem(ctx, prefix)
		if err != nil {
			t.Fatalf("EarliestRetryableItem(%q): %v", prefix, err)
		}
		return item
	}
	fail := func(item string, times int) {
		t.Helper()
		for range times {
			if _, err := s.RecordFailure(ctx, item, "HTTP 500"); err != nil {
				t.Fatalf("RecordFailure: %v", err)
			}
		}
	}

	if got := earliest("activities:"); got != "" {
		t.Errorf("no failures: got %q, want none", got)
	}
	fail("activities:2026-03-01", store.MaxAttempts) // skipped
	fail("activities:2026-05-01", 1)
	fail("activities:2026-04-01", store.MaxAttempts-1)
	fail("daily:2026-01-01", 1) // other prefix
	if got := earliest("activities:"); got != "activities:2026-04-01" {
		t.Errorf("got %q, want the earliest below MaxAttempts", got)
	}
	if err := s.ResetSkipped(ctx); err != nil {
		t.Fatalf("ResetSkipped: %v", err)
	}
	if got := earliest("activities:"); got != "activities:2026-03-01" {
		t.Errorf("after ResetSkipped: got %q, want the reset item", got)
	}
	if got := earliest("sleep:"); got != "" {
		t.Errorf("other kind: got %q, want none", got)
	}
}
