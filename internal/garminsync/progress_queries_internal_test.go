package garminsync

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestCorruptProgressRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad last sync end",
				"INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to, last_sync_at, last_sync_end) VALUES (1, '', '', '', '', 'later')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetProgress(t.Context(), database)
					return err
				},
			},
			{
				"bad last sync time",
				"INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to, last_sync_at) VALUES (1, '', '', '', 'soon')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetProgress(t.Context(), database)
					return err
				},
			},
		},
	)
}
