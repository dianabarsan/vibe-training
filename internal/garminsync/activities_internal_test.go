package garminsync

import (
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
					_, err := LatestActivities(t.Context(), database, 1)
					return err
				},
			},
			{
				"non-numeric distance",
				"UPDATE activities SET distance_m = 'far'",
				func(t *testing.T, database *db.DB) error {
					_, err := LatestActivities(t.Context(), database, 1)
					return err
				},
			},
		},
	)
}

func TestUpsertActivityFailuresAreReported(t *testing.T) {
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
					_, err := UpsertActivity(t.Context(), database, activity)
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
					_, err := UpsertActivity(t.Context(), database, activity)
					return err
				},
			},
			{
				"changed activity whose splits failure can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, database *db.DB) error {
					activity := testRun()
					activity.DistanceM++
					_, err := UpsertActivity(t.Context(), database, activity)
					return err
				},
			},
		},
	)
}
