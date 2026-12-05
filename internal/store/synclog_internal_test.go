package store

import "testing"

func TestSyncLogWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(t, []writeFault{
		{"failures that can't be cleared", "DELETE", "sync_failures", func(t *testing.T, s *Store) error {
			_, err := s.ClearFailures(t.Context(), "splits:")
			return err
		}},
		{"failure that can't be recorded", "INSERT", "sync_failures", func(t *testing.T, s *Store) error {
			_, err := s.RecordFailure(t.Context(), "x", "y")
			return err
		}},
	})
}

func TestCorruptSyncLogRowsAreReported(t *testing.T) {
	checkCorruptRows(t, []corruptRow{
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
	})
}
