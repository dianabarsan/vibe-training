package db

import (
	"testing"
	"time"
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
		"AddMessage":       func() error { _, err := database.AddMessage(ctx, Message{ChatID: 1, Role: "user"}); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s without a documents table succeeded", name)
		}
	}
}

func TestArchivingOnABrokenDatabaseIsReported(t *testing.T) {
	database := openTestStore(t)
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(
		t,
		database,
		`INSERT INTO memories (key, kind, source, text, reason, approx) VALUES ('k', 'fact', 'chat', 't', '', 0)`,
	)
	execSQL(t, database, "DROP TABLE documents")

	if err := database.DeleteMemory(t.Context(), 1, time.Time{}); err == nil {
		t.Error("DeleteMemory without a documents table succeeded")
	}
}
