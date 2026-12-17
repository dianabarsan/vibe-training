package garminsync

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

func TestSyncLogWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"failures that can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, database *db.DB) error {
					_, err := DeleteFailures(t.Context(), database, "splits:")
					return err
				},
			},
			{
				"failure that can't be recorded",
				"INSERT",
				"sync_failures",
				func(t *testing.T, database *db.DB) error {
					_, err := RecordFailure(t.Context(), database, "x", "y")
					return err
				},
			},
			{
				"error that can't be recorded",
				"INSERT",
				"errors",
				func(t *testing.T, database *db.DB) error {
					_, err := errorlog.Add(t.Context(), database.SQL(), errorlog.Error{Type: "sync"})
					return err
				},
			},
			{
				"sync that can't be started",
				"INSERT",
				"syncs",
				func(t *testing.T, database *db.DB) error {
					_, err := StartSync(t.Context(), database, "timer", time.Now())
					return err
				},
			},
			{
				"sync that can't be finished",
				"UPDATE",
				"syncs",
				func(t *testing.T, database *db.DB) error {
					id, err := StartSync(t.Context(), database, "timer", time.Now())
					if err != nil {
						t.Fatalf("StartSync: %v", err)
					}
					return FinishSync(t.Context(), database, id, SyncEnd{EndedAt: time.Now()})
				},
			},
		},
	)
}

func TestCorruptRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad error time",
				"INSERT INTO errors (at, type) VALUES ('then', 'sync')",
				func(t *testing.T, database *db.DB) error {
					_, err := errorlog.Recent(t.Context(), database.SQL(), "sync", 1)
					return err
				},
			},
			{
				"bad sync start",
				"INSERT INTO syncs (started_at, trigger) VALUES ('then', 'timer')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetSyncs(t.Context(), database, 1)
					return err
				},
			},
			{
				"bad sync end",
				"INSERT INTO syncs (started_at, ended_at, trigger) VALUES ('', 'then', 'timer')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetSyncs(t.Context(), database, 1)
					return err
				},
			},
		},
	)
}
