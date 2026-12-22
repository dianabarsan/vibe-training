package activities

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestCorruptSplitRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"non-numeric split",
				"INSERT INTO splits (activity_id, idx, distance_m, duration_s, avg_hr) VALUES (1, 0, 'far', 0, 0)",
				func(t *testing.T, database *db.DB) error {
					_, err := GetSplits(t.Context(), database, 1)
					return err
				},
			},
		},
	)
}
