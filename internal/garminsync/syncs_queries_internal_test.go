package garminsync

import (
	"database/sql"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// durationOf reads the duration_ms of sync id; Valid is false when it is NULL.
func durationOf(t *testing.T, database *db.DB, id int64) sql.NullInt64 {
	t.Helper()
	var duration sql.NullInt64
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT duration_ms FROM syncs WHERE id = ?`, id).Scan(&duration); err != nil {
		t.Fatalf("read duration of sync %d: %v", id, err)
	}
	return duration
}

func TestFinishSyncSetsDuration(t *testing.T) {
	database := openTestStore(t)
	started := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	id, err := StartSync(t.Context(), database, "timer", started)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishSync(t.Context(), database, id, SyncEnd{EndedAt: started.Add(1500 * time.Millisecond)}); err != nil {
		t.Fatal(err)
	}
	if got := durationOf(t, database, id); !got.Valid || got.Int64 != 1500 {
		t.Errorf("duration_ms = %+v, want 1500", got)
	}
}

func TestFinishSyncWithUnknownDurationLeavesItNull(t *testing.T) {
	database := openTestStore(t)
	started := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	ended := started.Add(time.Hour)
	id, err := StartSync(t.Context(), database, "timer", started)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishSync(t.Context(), database, id, SyncEnd{EndedAt: ended, DurationUnknown: true, Outcome: "failed"}); err != nil {
		t.Fatal(err)
	}
	if got := durationOf(t, database, id); got.Valid {
		t.Errorf("duration_ms = %+v, want NULL", got)
	}
	rows, err := GetSyncs(t.Context(), database, 1)
	if err != nil || len(rows) != 1 || !rows[0].EndedAt.Equal(ended) {
		t.Errorf("GetSyncs = %+v, %v; want one ended at %v", rows, err, ended)
	}
}
