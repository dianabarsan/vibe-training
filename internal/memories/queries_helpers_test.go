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
