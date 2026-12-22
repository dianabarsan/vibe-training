package activities

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestReplaceSplitsFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"split that can't be inserted",
				"INSERT",
				"splits",
				func(t *testing.T, database *db.DB) error {
					return ReplaceSplits(t.Context(), database, 1, []Split{{Index: 0}})
				},
			},
		},
	)
}
