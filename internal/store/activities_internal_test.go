package store

import "testing"

func TestActivityWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"changed activity whose splits can't be cleared",
				"DELETE",
				"splits",
				func(t *testing.T, store *Store) error {
					activity := testRun(1)
					activity.DistanceM++
					_, err := store.UpsertActivity(t.Context(), activity)
					return err
				},
			},
			{
				"changed activity whose no-splits mark can't be cleared",
				"UPDATE",
				"activities",
				func(t *testing.T, store *Store) error {
					activity := testRun(1)
					activity.DistanceM++
					_, err := store.UpsertActivity(t.Context(), activity)
					return err
				},
			},
			{
				"changed activity whose splits failure can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, store *Store) error {
					activity := testRun(1)
					activity.DistanceM++
					_, err := store.UpsertActivity(t.Context(), activity)
					return err
				},
			},
			{
				"deleted activity whose splits failure can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, store *Store) error {
					_, err := store.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-01", nil)
					return err
				},
			},
			{
				"activity that can't be deleted",
				"DELETE",
				"activities",
				func(t *testing.T, store *Store) error {
					_, err := store.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-01", nil)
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
				func(t *testing.T, store *Store) error {
					_, err := store.LatestActivities(t.Context(), 1)
					return err
				},
			},
			{
				"non-numeric distance",
				"UPDATE activities SET distance_m = 'far'",
				func(t *testing.T, store *Store) error {
					_, err := store.LatestActivities(t.Context(), 1)
					return err
				},
			},
		},
	)
}
