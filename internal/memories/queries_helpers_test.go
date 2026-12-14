package memories_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// mustCreateChat stores a chat with one user message, for entries that point
// at a chat message.
func mustCreateChat(t *testing.T, database *db.DB) (chat.Chat, chat.Message) {
	t.Helper()
	first := chat.Message{Role: "user", Content: "hello", CreatedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	conversation, saved, err := chat.CreateChat(t.Context(), database, "t", first)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, saved
}
