package memories_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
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
