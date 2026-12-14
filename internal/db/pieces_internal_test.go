package db

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

const archiveRowSQL = "INSERT INTO memory_archive (key, kind, source, text, archived_at, archived_by) VALUES ('k', 'fact', 'chat', 't', '', 'me')"

func TestParseTime(t *testing.T) {
	if got, err := ParseTime(""); err != nil || !got.IsZero() {
		t.Errorf("ParseTime(\"\") = %v, %v; want the zero time", got, err)
	}
	moment := time.Date(2026, 12, 9, 10, 0, 0, 5, time.UTC)
	if got, err := ParseTime(FormatTime(moment)); err != nil || !got.Equal(moment) {
		t.Errorf("round trip = %v, %v; want %v", got, err, moment)
	}
	if _, err := ParseTime("yesterday"); err == nil {
		t.Error("ParseTime(\"yesterday\") succeeded")
	}
}

func TestScanAllStopsAtScanError(t *testing.T) {
	database := openTestStore(t)
	failure := errors.New("scan failed")
	rows, err := database.conn.QueryContext(t.Context(), "SELECT 1 UNION ALL SELECT 2")

	_, err = ScanAll(rows, err, func(*sql.Rows) (int, error) { return 0, failure })

	if !errors.Is(err, failure) {
		t.Errorf("ScanAll = %v, want the scan error", err)
	}
}

func TestInsertPieceStoresEmptyDateAsNull(t *testing.T) {
	database := openTestStore(t)

	err := database.InTx(t.Context(), func(tx *sql.Tx) error {
		return InsertPiece(t.Context(), tx, Document{Kind: KindMemoryArchive, Text: "t", LinkID: 1})
	})
	if err != nil {
		t.Fatalf("InsertPiece: %v", err)
	}
	var date sql.NullString
	if err := database.conn.QueryRowContext(t.Context(), "SELECT date FROM documents").Scan(&date); err != nil || date.Valid {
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
			func(tx *sql.Tx) error { return InsertPiece(t.Context(), tx, Document{Kind: KindMemoryArchive}) },
		},
		{
			"archive without a memory_archive table",
			[]string{"DROP TABLE memory_archive"},
			func(tx *sql.Tx) error { return InsertArchivePieces(t.Context(), tx, 0) },
		},
		{
			"corrupt archive row",
			[]string{archiveRowSQL, "UPDATE memory_archive SET approx = 'maybe'"},
			func(tx *sql.Tx) error { return InsertArchivePieces(t.Context(), tx, 0) },
		},
		{
			"archive piece without a documents table",
			[]string{archiveRowSQL, "DROP TABLE documents"},
			func(tx *sql.Tx) error { return InsertArchivePieces(t.Context(), tx, 0) },
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openTestStore(t)
			for _, query := range test.setup {
				execSQL(t, database, query)
			}
			if err := database.InTx(t.Context(), test.write); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}

func TestCorruptDocumentRowIsReported(t *testing.T) {
	database := openTestStore(t)
	execSQL(t, database, "INSERT INTO documents (kind, approx, text, link_id) VALUES ('memory_archive', 'maybe', 't', 1)")

	if _, err := database.PendingDocuments(t.Context(), "embed-model", 10); err == nil {
		t.Error("PendingDocuments read a corrupt row")
	}
}
