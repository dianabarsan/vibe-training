package store_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestProgressRoundTrip(t *testing.T) {
	s := openStore(t)
	ctx := t.Context()

	got, err := s.GetProgress(ctx)
	if err != nil {
		t.Fatalf("GetProgress on empty store: %v", err)
	}
	if got != (store.Progress{}) {
		t.Errorf("empty store: GetProgress = %+v, want zero", got)
	}

	steps := []store.Progress{
		{BackfillFrom: "2025-12-03", ActivitiesDoneTo: "2026-06-01"},
		{
			BackfillFrom:     "2024-12-03",
			ActivitiesDoneTo: "2026-12-05",
			HealthDoneTo:     "2026-12-05",
			LastSyncAt:       time.Date(2026, 12, 4, 9, 30, 0, 123, time.FixedZone("EET", 2*60*60)),
		},
	}
	for _, want := range steps {
		if err := s.SetProgress(ctx, want); err != nil {
			t.Fatalf("SetProgress: %v", err)
		}
		got, err := s.GetProgress(ctx)
		if err != nil {
			t.Fatalf("GetProgress: %v", err)
		}
		if !got.LastSyncAt.Equal(want.LastSyncAt) || got.LastSyncAt.IsZero() != want.LastSyncAt.IsZero() {
			t.Errorf("LastSyncAt = %v, want %v", got.LastSyncAt, want.LastSyncAt)
		}
		got.LastSyncAt = want.LastSyncAt
		if got != want {
			t.Errorf("GetProgress = %+v, want %+v", got, want)
		}
	}
}
