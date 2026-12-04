package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// These tests reach into the database to break it in ways the public API
// can't, so the error paths are known to report failures instead of hiding
// them.

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

func execSQL(t *testing.T, s *Store, query string) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// failOn makes every statement of the given event on table fail.
func failOn(t *testing.T, s *Store, event, table string) {
	t.Helper()
	execSQL(t, s, "CREATE TRIGGER fail_"+event+"_"+table+" BEFORE "+event+" ON "+table+
		" BEGIN SELECT RAISE(ABORT, 'injected failure'); END")
}

func testRun(id int64) Activity {
	return Activity{
		ID: id, StartLocal: time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC), Day: "2026-12-01",
		TypeKey: "running", DistanceM: 5000, DurationS: 1500, Raw: json.RawMessage(`{}`),
	}
}

func mustUpsertRun(t *testing.T, s *Store, a Activity) {
	t.Helper()
	if _, err := s.UpsertActivity(t.Context(), a); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
}

func TestWriteFailuresAreReported(t *testing.T) {
	tests := []struct {
		name         string
		event, table string
		act          func(t *testing.T, s *Store) error
	}{
		{"changed activity whose splits can't be cleared", "DELETE", "splits", func(t *testing.T, s *Store) error {
			a := testRun(1)
			a.DistanceM++
			_, err := s.UpsertActivity(t.Context(), a)
			return err
		}},
		{"changed activity whose no-splits mark can't be cleared", "UPDATE", "activities", func(t *testing.T, s *Store) error {
			a := testRun(1)
			a.DistanceM++
			_, err := s.UpsertActivity(t.Context(), a)
			return err
		}},
		{"changed activity whose splits failure can't be cleared", "DELETE", "sync_failures", func(t *testing.T, s *Store) error {
			a := testRun(1)
			a.DistanceM++
			_, err := s.UpsertActivity(t.Context(), a)
			return err
		}},
		{"deleted activity whose splits failure can't be cleared", "DELETE", "sync_failures", func(t *testing.T, s *Store) error {
			_, err := s.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-01", nil)
			return err
		}},
		{"activity that can't be deleted", "DELETE", "activities", func(t *testing.T, s *Store) error {
			_, err := s.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-01", nil)
			return err
		}},
		{"split that can't be inserted", "INSERT", "splits", func(t *testing.T, s *Store) error {
			return s.ReplaceSplits(t.Context(), 1, []Split{{Index: 0}})
		}},
		{"old splits that can't be deleted", "DELETE", "splits", func(t *testing.T, s *Store) error {
			return s.MarkNoSplits(t.Context(), 1)
		}},
		{"failures that can't be cleared", "DELETE", "sync_failures", func(t *testing.T, s *Store) error {
			_, err := s.ClearFailures(t.Context(), "splits:")
			return err
		}},
		{"failure that can't be recorded", "INSERT", "sync_failures", func(t *testing.T, s *Store) error {
			_, err := s.RecordFailure(t.Context(), "x", "y")
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			mustUpsertRun(t, s, testRun(1))
			// Delete triggers fire only on existing rows.
			execSQL(t, s, "INSERT INTO splits VALUES (1, 0, 1000, 300, 0, FALSE)")
			execSQL(t, s, "INSERT INTO sync_failures VALUES ('"+SplitsItem(1)+"', 1, 'HTTP 500')")
			failOn(t, s, tt.event, tt.table)
			if err := tt.act(t, s); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}

func TestCorruptRowsAreReported(t *testing.T) {
	tests := []struct {
		name    string
		corrupt string
		read    func(t *testing.T, s *Store) error
	}{
		{"bad start time", "UPDATE activities SET start_local = 'yesterday'", func(t *testing.T, s *Store) error {
			_, err := s.LatestActivities(t.Context(), 1)
			return err
		}},
		{"non-numeric distance", "UPDATE activities SET distance_m = 'far'", func(t *testing.T, s *Store) error {
			_, err := s.LatestActivities(t.Context(), 1)
			return err
		}},
		{"non-numeric split", "INSERT INTO splits VALUES (1, 0, 'far', 0, 0, FALSE)", func(t *testing.T, s *Store) error {
			_, err := s.Splits(t.Context(), 1)
			return err
		}},
		{"bad last sync end", "INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to, last_sync_at, last_sync_end) VALUES (1, '', '', '', '', 'later')", func(t *testing.T, s *Store) error {
			_, err := s.GetProgress(t.Context())
			return err
		}},
		{"bad last sync time", "INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to, last_sync_at) VALUES (1, '', '', '', 'soon')", func(t *testing.T, s *Store) error {
			_, err := s.GetProgress(t.Context())
			return err
		}},
		// SQLite lets a TEXT primary key be NULL, which no string can hold.
		{"null refused kind", "INSERT INTO refused_kinds VALUES (NULL, '2026-01-01')", func(t *testing.T, s *Store) error {
			_, err := s.RefusedKinds(t.Context())
			return err
		}},
		{"bad event time", "INSERT INTO sync_log (at, kind, phase, item, attempt, requests_so_far, reason) VALUES ('then', '', '', '', 0, 0, '')",
			func(t *testing.T, s *Store) error {
				_, err := s.Events(t.Context(), 1)
				return err
			}},
		{"non-numeric attempt", "INSERT INTO sync_log (at, kind, phase, item, attempt, requests_so_far, reason) VALUES ('', '', '', '', 'one', 0, '')",
			func(t *testing.T, s *Store) error {
				_, err := s.Events(t.Context(), 1)
				return err
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			mustUpsertRun(t, s, testRun(1))
			execSQL(t, s, tt.corrupt)
			if err := tt.read(t, s); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}
