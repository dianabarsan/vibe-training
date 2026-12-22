package memories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

var memoryAt = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

// remember saves a tool message that remembers entry and returns its row.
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

func TestAddMessageWithMemoryAppendsLikeAddMessage(t *testing.T) {
	database := openStore(t)
	conversation, first := mustCreateChat(t, database)

	message := remember(t, database, conversation.ID, memories.Memory{Key: "goal", Type: memories.TypeFact, Text: "x"}, "")

	if message.ID == 0 || message.Seq != first.Seq+1 || message.CreatedAt.Location() != time.UTC {
		t.Errorf("message = %+v", message)
	}
	got, err := chats.GetChat(t.Context(), database, conversation.ID)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !got.LastMessageAt.Equal(memoryAt) {
		t.Errorf("last_message_at = %v, want %v", got.LastMessageAt, memoryAt)
	}
}

func TestRememberWritesChatEntry(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	message := remember(
		t,
		database,
		conversation.ID,
		memories.Memory{
			Key:    "knee",
			Type:   memories.TypeCoachNote,
			Source: memories.SourceBlock, // the store forces chat
			Text:   "sore knee",
			Reason: "said so",
			Date:   "2026-12-01 07:30:00",
			Approx: true,
		},
		"",
	)

	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	want := memories.Memory{
		ID:        all[0].ID,
		Key:       "knee",
		Type:      memories.TypeCoachNote,
		Source:    memories.SourceChat,
		Text:      "sore knee",
		Reason:    "said so",
		MessageID: message.ID,
		Date:      "2026-12-01 07:30:00",
		Approx:    true,
	}
	if len(all) != 1 || all[0] != want {
		t.Errorf("memories = %+v, want %+v", all, want)
	}
}

func TestForgetUnknownKeyChangesNothing(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	remember(t, database, conversation.ID, memories.Memory{Key: "goal", Type: memories.TypeFact, Text: "x"}, "")

	_, err := chats.AddMessageWithMemory(
		t.Context(), database,
		chats.Message{ChatID: conversation.ID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
		memories.Change{Forget: "nothing", Reason: "r"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	if len(all) != 1 || all[0].Key != "goal" {
		t.Errorf("memories = %+v, want goal only", all)
	}
}

func TestGetMemoriesSortedBySourceThenKey(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	remember(t, database, conversation.ID, memories.Memory{Key: "b", Type: memories.TypeFact, Text: "x"}, "")
	remember(t, database, conversation.ID, memories.Memory{Key: "a", Type: memories.TypeFact, Text: "x"}, "")
	version := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, version.ID, memories.Memory{Key: "z", Text: "x"}, memories.Memory{Key: "y", Text: "x"})

	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	var order []string
	for _, memory := range all {
		order = append(order, memory.Source+"/"+memory.Key)
	}
	want := []string{"block/y", "block/z", "chat/a", "chat/b"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for index := range want {
		if order[index] != want[index] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

func TestEditBlockEntryNotFound(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, version.ID, memories.Memory{Key: "runs", Text: "x"})
	block := blockEntries(t, database)[0]

	if err := memories.EditMemory(t.Context(), database, block.ID, memories.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("edit block: err = %v, want ErrNotFound", err)
	}
	if err := memories.EditMemory(t.Context(), database, 999, memories.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("edit unknown: err = %v, want ErrNotFound", err)
	}
	if got := blockEntries(t, database); len(got) != 1 || got[0].Text != "x" {
		t.Errorf("block entries = %+v, want unchanged", got)
	}
}

func TestMemoriesQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetMemories": func() error { _, err := memories.GetMemories(ctx, database); return err },
			"EditMemory":  func() error { return memories.EditMemory(ctx, database, 1, memories.MemoryEdit{}, time.Now()) },
		}
	})
}
