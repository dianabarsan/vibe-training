package store

import (
	"testing"
	"time"
)

func TestDocumentCallsOnABrokenDatabaseAreReported(t *testing.T) {
	store := openTestStore(t)
	execSQL(t, store, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(t, store, "DROP TABLE documents")
	ctx := t.Context()
	calls := map[string]func() error{
		"PendingDocuments": func() error { _, err := store.PendingDocuments(ctx, "m", 1); return err },
		"SaveEmbeddings":   func() error { return store.SaveEmbeddings(ctx, []Embedded{{ID: 1}}) },
		"DocumentCounts":   func() error { _, _, err := store.DocumentCounts(ctx, "m"); return err },
		"SearchCandidates": func() error { _, err := store.SearchCandidates(ctx, "m", SearchFilter{}); return err },
		"AddMessage":       func() error { _, err := store.AddMessage(ctx, Message{ChatID: 1, Role: "user"}); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s without a documents table succeeded", name)
		}
	}
}

func TestArchivingOnABrokenDatabaseIsReported(t *testing.T) {
	store := openTestStore(t)
	execSQL(t, store, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(
		t,
		store,
		`INSERT INTO memories (key, kind, source, text, reason, approx) VALUES ('k', 'fact', 'chat', 't', '', 0)`,
	)
	execSQL(t, store, "DROP TABLE documents")

	if err := store.DeleteMemory(t.Context(), 1, time.Time{}); err == nil {
		t.Error("DeleteMemory without a documents table succeeded")
	}
}
