package server_test

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
)

func realDataSource(t *testing.T) (server.DataSource, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() }) // nothing to recover from at test end
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := garminsync.New(st, nil, &garminsync.RequestCounter{}, time.UTC, log, time.Now)
	return server.NewDataSource(w, st), st
}

func TestDataSourceEmptyStore(t *testing.T) {
	d, _ := realDataSource(t)

	sum, err := d.Summary(t.Context())
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if sum.HistoryFrom != "" || sum.SplitsDone != 0 || sum.SplitsTotal != 0 {
		t.Errorf("summary = %+v, want empty", sum)
	}
	if got := d.Status().State; got != garminsync.StateNotConnected {
		t.Errorf("state = %q, want not_connected", got)
	}
	splits, err := d.Splits(t.Context(), 999)
	if err != nil || len(splits) != 0 {
		t.Errorf("Splits(unknown) = %v, %v; want empty, nil", splits, err)
	}
	// Without a Garmin key these only have to be safe to call.
	d.TriggerIfStale()
	d.Refresh()
	d.FetchAnotherYear()
}

func TestDataSourceReadsStore(t *testing.T) {
	d, st := realDataSource(t)
	ctx := t.Context()
	start := time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC)
	run := store.Activity{
		ID: 5, StartLocal: start, Day: "2026-12-03", TypeKey: "running",
		Name: "Morning", DistanceM: 5000, DurationS: 1500, Raw: []byte(`{}`),
	}
	if _, err := st.UpsertActivity(ctx, run); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
	if err := st.SetProgress(ctx, store.Progress{BackfillFrom: "2025-12-04"}); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}
	if err := st.ReplaceSplits(ctx, 5, []store.Split{{Index: 1, DistanceM: 1000, DurationS: 300}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := st.UpsertHealthDay(ctx, "sleep", "2026-12-03", []byte(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}

	sum, err := d.Summary(ctx)
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if sum.Counts["running"] != 1 || sum.Health["sleep"] != 1 ||
		sum.SplitsDone != 1 || sum.SplitsTotal != 1 || sum.HistoryFrom != "2025-12-04" {
		t.Errorf("summary = %+v", sum)
	}
	acts, err := d.Latest(ctx, 20)
	if err != nil || len(acts) != 1 || acts[0].ID != 5 {
		t.Errorf("Latest = %v, %v", acts, err)
	}
	splits, err := d.Splits(ctx, 5)
	if err != nil || len(splits) != 1 {
		t.Errorf("Splits = %v, %v", splits, err)
	}
}

// History starts at the backfill day, even when the oldest year holds no
// activities (an extension into a year without runs).
func TestStatusHistoryFromIsBackfillDay(t *testing.T) {
	d, st := realDataSource(t)
	ctx := t.Context()
	run := store.Activity{
		ID: 5, StartLocal: time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC), Day: "2026-12-03",
		TypeKey: "running", DistanceM: 5000, DurationS: 1500, Raw: []byte(`{}`),
	}
	if _, err := st.UpsertActivity(ctx, run); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
	extended := store.Progress{
		BackfillFrom: "2024-12-04", ActivitiesDoneTo: "2026-12-04", HealthDoneTo: "2026-12-04",
		LastSyncAt: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	}
	if err := st.SetProgress(ctx, extended); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}
	h, c := dataServer(t, d)

	rec := do(h, dataRequest("GET", "/api/data/status", c))

	var got struct {
		HistoryFrom string `json:"historyFrom"`
	}
	decode(t, rec, &got)
	if got.HistoryFrom != "2024-12-04" {
		t.Errorf("historyFrom = %q, want 2024-12-04 (the backfill day)", got.HistoryFrom)
	}
}

func TestDataSourceClosedStoreErrors(t *testing.T) {
	d, st := realDataSource(t)
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := d.Summary(t.Context()); err == nil {
		t.Error("Summary on closed store: want error")
	}
	if _, err := d.Latest(t.Context(), 1); err == nil {
		t.Error("Latest on closed store: want error")
	}
	if _, err := d.Splits(t.Context(), 1); err == nil {
		t.Error("Splits on closed store: want error")
	}
}
