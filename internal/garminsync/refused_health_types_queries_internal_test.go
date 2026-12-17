package garminsync

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestCorruptHealthRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			// SQLite lets a TEXT primary key be NULL, which no string can hold.
			{
				"null refused type",
				"INSERT INTO refused_health_types VALUES (NULL, '2026-01-01')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetRefusedHealthTypes(t.Context(), database)
					return err
				},
			},
		},
	)
}
