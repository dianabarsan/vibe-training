package garminsync

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestActivityWriteFailuresAreReported(t *testing.T) {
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
