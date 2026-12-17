package activities

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestDeleteActivitiesNotInFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"activity that can't be deleted",
				"DELETE",
				"activities",
				func(t *testing.T, database *db.DB) error {
					_, err := deleteNotIn(t.Context(), database, "2026-12-01", "2026-12-01", nil)
					return err
				},
			},
		},
	)
}
