package activities_test

import (
	"context"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// queryCalls returns one call of each query, by name.
func queryCalls(ctx context.Context, database *db.DB) map[string]func() error {
	return map[string]func() error{
		"Upsert": func() error {
			_, err := activities.Upsert(ctx, database, activities.Activity{ID: 1})
			return err
		},
		"ReplaceBetween": func() error {
			_, err := activities.ReplaceBetween(ctx, database, "2026-01-01", "2026-12-31", nil)
			return err
		},
		"Latest":            func() error { _, err := activities.Latest(ctx, database, 1); return err },
		"Counts":            func() error { _, err := activities.Counts(ctx, database); return err },
		"Types":             func() error { _, err := activities.Types(ctx, database); return err },
		"Between":           func() error { _, err := activities.Between(ctx, database, "2026-01-01", "2026-12-31", ""); return err },
		"ByID":              func() error { _, err := activities.ByID(ctx, database, 1); return err },
		"ReplaceSplits":     func() error { return activities.ReplaceSplits(ctx, database, 1, nil) },
		"Splits":            func() error { _, err := activities.Splits(ctx, database, 1); return err },
		"MarkNoSplits":      func() error { return activities.MarkNoSplits(ctx, database, 1) },
		"RunsNeedingSplits": func() error { _, err := activities.RunsNeedingSplits(ctx, database, 1); return err },
		"SplitCounts":       func() error { _, _, err := activities.SplitCounts(ctx, database); return err },
	}
}

// TestQueriesReturnDatabaseErrors checks every query hands back the database's
// own error instead of hiding it or failing some other way.
func TestQueriesReturnDatabaseErrors(t *testing.T) {
	database := openStore(t)
	breakDatabase(t, database)
	for name, call := range queryCalls(t.Context(), database) {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}
