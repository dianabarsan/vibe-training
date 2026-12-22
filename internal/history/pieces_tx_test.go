package history_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
)

// TestAddRollsBackWithCaller checks Add writes in the caller's transaction:
// when the caller's work fails, the piece is not kept.
func TestAddRollsBackWithCaller(t *testing.T) {
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	failed := errors.New("caller failed")

	err = database.InTx(t.Context(), func(tx *sql.Tx) error {
		piece := history.Piece{Type: history.TypeUserMessage, Date: "2026-12-10 09:00:00", Text: "knee hurts", LinkID: 1}
		if err := history.Add(t.Context(), tx, piece); err != nil {
			t.Fatalf("Add: %v", err)
		}
		return failed
	})

	if !errors.Is(err, failed) {
		t.Fatalf("InTx = %v, want the caller's error", err)
	}
	var count int
	if err := database.SQL().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM documents").Scan(&count); err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 0 {
		t.Errorf("documents = %d, want 0", count)
	}
}
