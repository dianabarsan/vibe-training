package memories_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// mustCreateChat stores a chat with one user message, for entries that point
// at a chat message.
func mustCreateChat(t *testing.T, database *db.DB) (chats.Chat, chats.Message) {
	t.Helper()
	first := chats.Message{Role: "user", Content: "hello", CreatedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	conversation, saved, err := chats.CreateChat(t.Context(), database, "t", first)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, saved
}

// breakDatabase drops every table of database, so each query fails with the
// database's own "no such table" error.
func breakDatabase(t *testing.T, database *db.DB) {
	t.Helper()
	rows, err := database.SQL().QueryContext(t.Context(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close rows: %v", err)
	}
	if _, err := database.SQL().ExecContext(t.Context(), "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("foreign keys off: %v", err)
	}
	for _, table := range tables {
		if _, err := database.SQL().ExecContext(t.Context(), "DROP TABLE "+table); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
}

// wantDatabaseErrors runs each call of calls against a broken database and
// checks it hands back the database's own error instead of hiding it or
// failing some other way.
func wantDatabaseErrors(t *testing.T, calls func(ctx context.Context, database *db.DB) map[string]func() error) {
	t.Helper()
	database := openStore(t)
	breakDatabase(t, database)
	for name, call := range calls(t.Context(), database) {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}

// splitOnlyModel is a full llmconnector.Model whose only working call is
// ForceTool, the one the split uses.
type splitOnlyModel struct{ *fakeModel }

func (splitOnlyModel) Chat(context.Context, []llmconnector.Message, []llmconnector.Tool) (llmconnector.Reply, error) {
	return llmconnector.Reply{}, errors.New("not used")
}

func (splitOnlyModel) Embed(context.Context, string, []string) (llmconnector.Embeddings, error) {
	return llmconnector.Embeddings{}, errors.New("not used")
}
