package store

import "testing"

func TestCorruptHealthRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			// SQLite lets a TEXT primary key be NULL, which no string can hold.
			{
				"null refused kind",
				"INSERT INTO refused_kinds VALUES (NULL, '2026-01-01')",
				func(t *testing.T, store *Store) error {
					_, err := store.RefusedKinds(t.Context())
					return err
				},
			},
		},
	)
}
