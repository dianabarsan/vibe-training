package db

import "testing"

func TestSplitWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"split that can't be inserted",
				"INSERT",
				"splits",
				func(t *testing.T, database *DB) error {
					return database.ReplaceSplits(t.Context(), 1, []Split{{Index: 0}})
				},
			},
			{
				"old splits that can't be deleted",
				"DELETE",
				"splits",
				func(t *testing.T, database *DB) error {
					return database.MarkNoSplits(t.Context(), 1)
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
				func(t *testing.T, database *DB) error {
					_, err := database.Splits(t.Context(), 1)
					return err
				},
			},
		},
	)
}
