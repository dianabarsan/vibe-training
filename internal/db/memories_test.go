package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

var memoryAt = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

// remember saves a tool message that remembers entry and returns its row.
func remember(t *testing.T, database *db.DB, chatID int64, entry db.Memory, reason string) db.Message {
	t.Helper()
	message, err := database.AddMessageWithMemory(
		t.Context(),
		db.Message{ChatID: chatID, Turn: 1, Role: "tool", ToolName: "remember", CreatedAt: memoryAt},
		db.MemoryChange{Remember: &entry, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}

func TestAddMessageWithMemoryAppendsLikeAddMessage(t *testing.T) {
	database := openStore(t)
	chat, first := mustCreateChat(t, database, "t")

	message := remember(t, database, chat.ID, db.Memory{Key: "goal", Kind: db.KindFact, Text: "x"}, "")

	if message.ID == 0 || message.Seq != first.Seq+1 || message.CreatedAt.Location() != time.UTC {
		t.Errorf("message = %+v", message)
	}
	got, err := database.Chat(t.Context(), chat.ID)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !got.LastMessageAt.Equal(memoryAt) {
		t.Errorf("last_message_at = %v, want %v", got.LastMessageAt, memoryAt)
	}
}

func TestRememberWritesChatEntry(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "t")
	message := remember(
		t,
		database,
		chat.ID,
		db.Memory{
			Key:    "knee",
			Kind:   db.KindCoachNote,
			Source: db.SourceBlock, // the store forces chat
			Text:   "sore knee",
			Reason: "said so",
			Date:   "2026-12-01 07:30:00",
			Approx: true,
		},
		"",
	)

	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	want := db.Memory{
		ID:        all[0].ID,
		Key:       "knee",
		Kind:      db.KindCoachNote,
		Source:    db.SourceChat,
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
	chat, _ := mustCreateChat(t, database, "t")
	remember(t, database, chat.ID, db.Memory{Key: "goal", Kind: db.KindFact, Text: "x"}, "")

	_, err := database.AddMessageWithMemory(
		t.Context(),
		db.Message{ChatID: chat.ID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
		db.MemoryChange{Forget: "nothing", Reason: "r"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	if len(all) != 1 || all[0].Key != "goal" {
		t.Errorf("memories = %+v, want goal only", all)
	}
}

func TestMemoriesSortedBySourceThenKey(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "t")
	remember(t, database, chat.ID, db.Memory{Key: "b", Kind: db.KindFact, Text: "x"}, "")
	remember(t, database, chat.ID, db.Memory{Key: "a", Kind: db.KindFact, Text: "x"}, "")
	version := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, version.ID, db.Memory{Key: "z", Text: "x"}, db.Memory{Key: "y", Text: "x"})

	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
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

func TestEditOrDeleteBlockEntryNotFound(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, version.ID, db.Memory{Key: "runs", Text: "x"})
	block := blockEntries(t, database)[0]

	if err := database.EditMemory(t.Context(), block.ID, db.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("edit block: err = %v, want ErrNotFound", err)
	}
	if err := database.DeleteMemory(t.Context(), block.ID, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("delete block: err = %v, want ErrNotFound", err)
	}
	if err := database.EditMemory(t.Context(), 999, db.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("edit unknown: err = %v, want ErrNotFound", err)
	}
	if err := database.DeleteMemory(t.Context(), 999, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("delete unknown: err = %v, want ErrNotFound", err)
	}
	if got := blockEntries(t, database); len(got) != 1 || got[0].Text != "x" {
		t.Errorf("block entries = %+v, want unchanged", got)
	}
}
