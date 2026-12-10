package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

var memoryAt = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

// remember saves a tool message that remembers entry and returns its row.
func remember(t *testing.T, db *store.Store, chatID int64, entry store.Memory, reason string) store.Message {
	t.Helper()
	message, err := db.AddMessageWithMemory(
		t.Context(),
		store.Message{ChatID: chatID, Turn: 1, Role: "tool", ToolName: "remember", CreatedAt: memoryAt},
		store.MemoryChange{Remember: &entry, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}

func TestAddMessageWithMemoryAppendsLikeAddMessage(t *testing.T) {
	db := openStore(t)
	chat, first := mustCreateChat(t, db, "t")

	message := remember(t, db, chat.ID, store.Memory{Key: "goal", Kind: store.KindFact, Text: "x"}, "")

	if message.ID == 0 || message.Seq != first.Seq+1 || message.CreatedAt.Location() != time.UTC {
		t.Errorf("message = %+v", message)
	}
	got, err := db.Chat(t.Context(), chat.ID)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !got.LastMessageAt.Equal(memoryAt) {
		t.Errorf("last_message_at = %v, want %v", got.LastMessageAt, memoryAt)
	}
}

func TestRememberWritesChatEntry(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "t")
	message := remember(
		t,
		db,
		chat.ID,
		store.Memory{
			Key:    "knee",
			Kind:   store.KindCoachNote,
			Source: store.SourceBlock, // the store forces chat
			Text:   "sore knee",
			Reason: "said so",
			Date:   "2026-12-01 07:30:00",
			Approx: true,
		},
		"",
	)

	all, err := db.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	want := store.Memory{
		ID:        all[0].ID,
		Key:       "knee",
		Kind:      store.KindCoachNote,
		Source:    store.SourceChat,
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
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "t")
	remember(t, db, chat.ID, store.Memory{Key: "goal", Kind: store.KindFact, Text: "x"}, "")

	_, err := db.AddMessageWithMemory(
		t.Context(),
		store.Message{ChatID: chat.ID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
		store.MemoryChange{Forget: "nothing", Reason: "r"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	all, err := db.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	if len(all) != 1 || all[0].Key != "goal" {
		t.Errorf("memories = %+v, want goal only", all)
	}
}

func TestMemoriesSortedBySourceThenKey(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "t")
	remember(t, db, chat.ID, store.Memory{Key: "b", Kind: store.KindFact, Text: "x"}, "")
	remember(t, db, chat.ID, store.Memory{Key: "a", Kind: store.KindFact, Text: "x"}, "")
	version := mustAddAboutMe(t, db, "one")
	mustWriteSplit(t, db, version.ID, store.Memory{Key: "z", Text: "x"}, store.Memory{Key: "y", Text: "x"})

	all, err := db.Memories(t.Context())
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
	db := openStore(t)
	version := mustAddAboutMe(t, db, "one")
	mustWriteSplit(t, db, version.ID, store.Memory{Key: "runs", Text: "x"})
	block := blockEntries(t, db)[0]

	if err := db.EditMemory(t.Context(), block.ID, store.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("edit block: err = %v, want ErrNotFound", err)
	}
	if err := db.DeleteMemory(t.Context(), block.ID, memoryAt); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete block: err = %v, want ErrNotFound", err)
	}
	if err := db.EditMemory(t.Context(), 999, store.MemoryEdit{Text: "y"}, memoryAt); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("edit unknown: err = %v, want ErrNotFound", err)
	}
	if err := db.DeleteMemory(t.Context(), 999, memoryAt); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete unknown: err = %v, want ErrNotFound", err)
	}
	if got := blockEntries(t, db); len(got) != 1 || got[0].Text != "x" {
		t.Errorf("block entries = %+v, want unchanged", got)
	}
}
