package garminsync

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestDeleteActivitiesNotInFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"deleted activity whose splits failure can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, database *db.DB) error {
					_, err := DeleteActivitiesNotIn(t.Context(), database, "2026-12-01", "2026-12-01", nil)
					return err
				},
			},
			{
				"activity that can't be deleted",
				"DELETE",
				"activities",
				func(t *testing.T, database *db.DB) error {
					_, err := DeleteActivitiesNotIn(t.Context(), database, "2026-12-01", "2026-12-01", nil)
					return err
				},
			},
		},
	)
}
