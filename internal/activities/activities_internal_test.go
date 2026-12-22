package activities

import (
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestCorruptActivityRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad start time",
				"UPDATE activities SET start_local = 'yesterday'",
				func(t *testing.T, database *db.DB) error {
					_, err := GetLatest(t.Context(), database, 1)
					return err
				},
			},
			{
				"non-numeric distance",
				"UPDATE activities SET distance_m = 'far'",
				func(t *testing.T, database *db.DB) error {
					_, err := GetLatest(t.Context(), database, 1)
					return err
				},
			},
		},
	)
}

func TestUpsertFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"changed activity whose splits can't be cleared",
				"DELETE",
				"splits",
				func(t *testing.T, database *db.DB) error {
					activity := testRun()
					activity.DistanceM++
					_, err := Upsert(t.Context(), database, activity)
					return err
				},
			},
			{
				"changed activity whose no-splits mark can't be cleared",
				"UPDATE",
				"activities",
				func(t *testing.T, database *db.DB) error {
					activity := testRun()
					activity.DistanceM++
					_, err := Upsert(t.Context(), database, activity)
					return err
				},
			},
		},
	)
}

func TestReplaceBetweenReturnsTouchedSoFarOnError(t *testing.T) {
	database := openTestStore(t)
	mustUpsertRun(t, database, testRun())
	gone := testRun()
	gone.ID = 2
	mustUpsertRun(t, database, gone)
	changed := testRun()
	changed.DistanceM++
	failOn(t, database, "DELETE", "activities")

	touched, err := ReplaceBetween(t.Context(), database, changed.Day, changed.Day, []Activity{changed})

	if err == nil {
		t.Fatal("ReplaceBetween succeeded, want the injected delete failure")
	}
	if !slices.Equal(touched, []int64{1}) {
		t.Errorf("touched = %v, want [1]: the changed run written before the failure", touched)
	}
}
