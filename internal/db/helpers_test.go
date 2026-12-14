package db_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// openStore opens a fresh store in a temporary folder and closes it after the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return database
}

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location {
	return time.FixedZone("test", 2*3600)
}

// TODO(refactor Tasks 10 and 12): these tests move to memories and history,
// which then seed chats the same way.

var chatStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.FixedZone("east", 2*3600))

func userMessage(content string, at time.Time) chats.Message {
	return chats.Message{Role: "user", Content: content, CreatedAt: at}
}

func mustCreateChat(t *testing.T, database *db.DB) (chats.Chat, chats.Message) {
	t.Helper()
	conversation, first, err := chats.CreateChat(t.Context(), database, "chat", userMessage("hello", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, first
}

var memoryAt = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

// remember saves a remember tool row with entry, as chat does.
func remember(t *testing.T, database *db.DB, chatID int64, entry memories.Memory, reason string) chats.Message {
	t.Helper()
	message, err := chats.AddMessageWithMemory(
		t.Context(), database,
		chats.Message{ChatID: chatID, Turn: 1, Role: "tool", ToolName: "remember", CreatedAt: memoryAt},
		memories.Change{Remember: &entry, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}
