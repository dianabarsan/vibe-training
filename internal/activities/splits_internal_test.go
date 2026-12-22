package activities

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestMarkNoSplitsFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"old splits that can't be deleted",
				"DELETE",
				"splits",
				func(t *testing.T, database *db.DB) error {
					return MarkNoSplits(t.Context(), database, 1)
				},
			},
		},
	)
}

func TestCorruptSplitRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"non-numeric split",
				"INSERT INTO splits (activity_id, idx, distance_m, duration_s, avg_hr, partial) VALUES (1, 0, 'far', 0, 0, FALSE)",
				func(t *testing.T, database *db.DB) error {
					_, err := GetSplits(t.Context(), database, 1)
					return err
				},
			},
		},
	)
}
