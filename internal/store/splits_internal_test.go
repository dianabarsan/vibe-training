package store

import "testing"

func TestSplitWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(t, []writeFault{
		{"split that can't be inserted", "INSERT", "splits", func(t *testing.T, s *Store) error {
			return s.ReplaceSplits(t.Context(), 1, []Split{{Index: 0}})
		}},
		{"old splits that can't be deleted", "DELETE", "splits", func(t *testing.T, s *Store) error {
			return s.MarkNoSplits(t.Context(), 1)
		}},
	})
}

func TestCorruptSplitRowsAreReported(t *testing.T) {
	checkCorruptRows(t, []corruptRow{
		{"non-numeric split", "INSERT INTO splits VALUES (1, 0, 'far', 0, 0, FALSE)", func(t *testing.T, s *Store) error {
			_, err := s.Splits(t.Context(), 1)
			return err
		}},
	})
}
