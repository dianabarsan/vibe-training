package db

import (
	"testing"
)

func TestDocumentCallsOnABrokenDatabaseAreReported(t *testing.T) {
	database := openTestStore(t)
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(t, database, "DROP TABLE documents")
	ctx := t.Context()
	calls := map[string]func() error{
		"PendingDocuments": func() error { _, err := database.PendingDocuments(ctx, "m", 1); return err },
		"SaveEmbeddings":   func() error { return database.SaveEmbeddings(ctx, []Embedded{{ID: 1}}) },
		"DocumentCounts":   func() error { _, _, err := database.DocumentCounts(ctx, "m"); return err },
		"SearchCandidates": func() error { _, err := database.SearchCandidates(ctx, "m", SearchFilter{}); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s without a documents table succeeded", name)
		}
	}
}
