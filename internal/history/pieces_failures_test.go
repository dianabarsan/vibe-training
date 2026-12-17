package history_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
)

const archiveRowSQL = "INSERT INTO memory_archive (key, type, source, text, archived_at, archived_by) VALUES ('k', 'fact', 'chat', 't', '', 'me')"

func openStoreForFailures(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func execSQL(t *testing.T, database *db.DB, query string) {
	t.Helper()
	if _, err := database.SQL().ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func TestAddStoresEmptyDateAsNull(t *testing.T) {
	database := openStoreForFailures(t)

	err := database.InTx(t.Context(), func(tx *sql.Tx) error {
		return history.Add(t.Context(), tx, history.Piece{Type: history.TypeMemoryArchive, Text: "t", LinkID: 1})
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	var date sql.NullString
	if err := database.SQL().QueryRowContext(t.Context(), "SELECT date FROM documents").Scan(&date); err != nil || date.Valid {
		t.Errorf("date = %v, %v; want NULL", date, err)
	}
}

func TestPieceWriteFailuresAreReported(t *testing.T) {
	tests := []struct {
		name  string
		setup []string
		write func(tx *sql.Tx) error
	}{
		{
			"piece without a documents table",
			[]string{"DROP TABLE documents"},
			func(tx *sql.Tx) error {
				return history.Add(t.Context(), tx, history.Piece{Type: history.TypeMemoryArchive})
			},
		},
		{
			"archive without a memory_archive table",
			[]string{"DROP TABLE memory_archive"},
			func(tx *sql.Tx) error { return history.AddArchivePieces(t.Context(), tx, 0) },
		},
		{
			"corrupt archive row",
			[]string{archiveRowSQL, "UPDATE memory_archive SET approx = 'maybe'"},
			func(tx *sql.Tx) error { return history.AddArchivePieces(t.Context(), tx, 0) },
		},
		{
			"archive piece without a documents table",
			[]string{archiveRowSQL, "DROP TABLE documents"},
			func(tx *sql.Tx) error { return history.AddArchivePieces(t.Context(), tx, 0) },
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openStoreForFailures(t)
			for _, query := range test.setup {
				execSQL(t, database, query)
			}
			if err := database.InTx(t.Context(), test.write); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}

func TestCorruptPieceRowIsReported(t *testing.T) {
	database := openStoreForFailures(t)
	execSQL(t, database, "INSERT INTO documents (type, approx, text, link_id) VALUES ('memory_archive', 'maybe', 't', 1)")

	if _, err := history.GetPendingPieces(t.Context(), database, "embed-model", 10); err == nil {
		t.Error("GetPendingPieces read a corrupt row")
	}
}

func TestPieceCallsOnABrokenDatabaseAreReported(t *testing.T) {
	database := openStoreForFailures(t)
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(t, database, "DROP TABLE documents")
	ctx := t.Context()
	calls := map[string]func() error{
		"GetPendingPieces": func() error { _, err := history.GetPendingPieces(ctx, database, "m", 1); return err },
		"SaveEmbeddings":   func() error { return history.SaveEmbeddings(ctx, database, []history.Embedded{{ID: 1}}) },
		"GetCountsByType":  func() error { _, _, err := history.GetEmbeddingCounts(ctx, database, "m"); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s without a documents table succeeded", name)
		}
	}
}
