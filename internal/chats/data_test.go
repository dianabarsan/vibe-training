package chats_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

var chatStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.FixedZone("east", 2*3600))

func userMessage(content string, at time.Time) chats.Message {
	return chats.Message{Role: "user", Content: content, CreatedAt: at}
}

func mustCreateChat(t *testing.T, database *db.DB) (chats.Chat, chats.Message) {
	t.Helper()
	conversation, first, err := chats.CreateChat(t.Context(), database, "hello", userMessage("hello", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, first
}

func TestCreateChatSavesFirstMessage(t *testing.T) {
	database := openStore(t)
	conversation, first := mustCreateChat(t, database)

	if first.CreatedAt.Location() != time.UTC {
		t.Errorf("first.CreatedAt location = %v, want UTC", first.CreatedAt.Location())
	}
	if first.Seq != 1 || first.Turn != 1 || first.ChatID != conversation.ID || first.ID == 0 {
		t.Errorf("first message = %+v", first)
	}
	if !conversation.StartedAt.Equal(chatStart) || !conversation.LastMessageAt.Equal(chatStart) {
		t.Errorf("chat times = %v, %v", conversation.StartedAt, conversation.LastMessageAt)
	}
	conversations, err := chats.GetChats(t.Context(), database)
	if err != nil {
		t.Fatalf("GetChats: %v", err)
	}
	if len(conversations) != 1 || conversations[0] != conversation {
		t.Errorf("GetChats = %+v, want [%+v]", conversations, conversation)
	}
}

func TestAddMessageNumbersSeq(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)

	later := chatStart.Add(time.Minute)
	second, err := chats.AddMessage(t.Context(), database, chats.Message{ChatID: conversation.ID, Turn: 1, Round: 1, Role: "assistant", CreatedAt: later})
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	third, err := chats.AddMessage(t.Context(), database, chats.Message{ChatID: conversation.ID, Turn: 1, Round: 1, Role: "tool", CreatedAt: later.Add(time.Minute)})
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	if second.Seq != 2 || third.Seq != 3 {
		t.Errorf("seq = %d, %d, want 2, 3", second.Seq, third.Seq)
	}
	got, err := chats.GetChat(t.Context(), database, conversation.ID)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !got.LastMessageAt.Equal(later.Add(time.Minute)) || !got.StartedAt.Equal(chatStart) {
		t.Errorf("chat times = %v, %v", got.StartedAt, got.LastMessageAt)
	}
}

func TestAddMessageKeepsEveryColumn(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	errorID, err := errorlog.Add(t.Context(), database.SQL(), errorlog.Error{At: chatStart, Type: "model", Message: "boom"})
	if err != nil {
		t.Fatalf("errorlog.Add: %v", err)
	}
	want := chats.Message{
		ChatID:     conversation.ID,
		Turn:       1,
		Round:      2,
		Role:       "assistant",
		Content:    "c",
		ToolCalls:  "[]",
		ToolCallID: "call_1",
		ToolName:   "get_sleep",
		ToolArgs:   "{}",
		Model:      "m",
		TokensIn:   10,
		TokensOut:  5,
		DurationMS: 120,
		IsError:    true,
		ErrorID:    errorID,
		DataFresh:  true,
		CreatedAt:  chatStart.Add(time.Second),
	}
	saved, err := chats.AddMessage(t.Context(), database, want)
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	got, err := chats.GetMessages(t.Context(), database, conversation.ID, 1)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	// AddMessage does not look the error up; GetMessages joins its message in.
	saved.ErrorMessage = "boom"
	if len(got) != 1 || got[0] != saved {
		t.Errorf("GetMessages = %+v, want [%+v]", got, saved)
	}
}

func TestGetMessagesAfterSeq(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	for range 3 {
		if _, err := chats.AddMessage(t.Context(), database, chats.Message{ChatID: conversation.ID, Turn: 1, Role: "tool", CreatedAt: chatStart}); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}
	got, err := chats.GetMessages(t.Context(), database, conversation.ID, 1)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(got) != 3 || got[0].Seq != 2 || got[2].Seq != 4 {
		t.Errorf("GetMessages after 1 = %+v", got)
	}
}

func TestGetChatsNewestFirst(t *testing.T) {
	database := openStore(t)
	older, _, err := chats.CreateChat(t.Context(), database, "older", userMessage("a", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	newer, _, err := chats.CreateChat(t.Context(), database, "newer", userMessage("b", chatStart.Add(time.Hour)))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	conversations, err := chats.GetChats(t.Context(), database)
	if err != nil {
		t.Fatalf("GetChats: %v", err)
	}
	if len(conversations) != 2 || conversations[0].ID != newer.ID || conversations[1].ID != older.ID {
		t.Errorf("GetChats = %+v", conversations)
	}
}

func TestChatUnknown(t *testing.T) {
	database := openStore(t)
	if _, err := chats.GetChat(t.Context(), database, 99); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Chat(99) error = %v, want ErrNotFound", err)
	}
	if _, err := chats.AddMessage(t.Context(), database, chats.Message{ChatID: 99, Role: "user"}); err == nil {
		t.Error("AddMessage to an unknown chat succeeded")
	}
}

func TestAddErrorMessageLinksBothWays(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	failedAt := chatStart.Add(time.Minute)
	message := chats.Message{ChatID: conversation.ID, Turn: 1, Round: 1, Role: "assistant", IsError: true, CreatedAt: failedAt}
	failure := errorlog.Error{At: failedAt, Type: "model", Code: "http_429", Message: "rate limited", Detail: "{}"}

	saved, err := chats.AddErrorMessage(t.Context(), database, message, failure)
	if err != nil {
		t.Fatalf("AddErrorMessage: %v", err)
	}
	rows, err := chats.GetMessages(t.Context(), database, conversation.ID, 1)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if saved.ErrorMessage != "rate limited" {
		t.Errorf("saved.ErrorMessage = %q, want the failure's message", saved.ErrorMessage)
	}
	if len(rows) != 1 || rows[0] != saved || saved.Seq != 2 || saved.ErrorID == 0 {
		t.Fatalf("GetMessages = %+v, want [%+v] with seq 2 and an error id", rows, saved)
	}
	recorded := listErrors(t, database, "model", 10)
	if len(recorded) != 1 || recorded[0].ID != saved.ErrorID || recorded[0].LinkID != saved.ID {
		t.Errorf("errors = %+v, want one linked to message %d with id %d", recorded, saved.ID, saved.ErrorID)
	}
	got, err := chats.GetChat(t.Context(), database, conversation.ID)
	if err != nil || !got.LastMessageAt.Equal(failedAt) {
		t.Errorf("Chat = %+v, %v; want last_message_at %v", got, err, failedAt)
	}
}

func TestAddErrorMessageUnknownChat(t *testing.T) {
	database := openStore(t)
	message := chats.Message{ChatID: 99, Role: "tool", IsError: true, CreatedAt: chatStart}

	_, err := chats.AddErrorMessage(t.Context(), database, message, errorlog.Error{At: chatStart, Type: "tool"})
	if err == nil {
		t.Fatal("AddErrorMessage for an unknown chat: want an error")
	}
	if !strings.Contains(err.Error(), "chat 99") {
		t.Errorf("error = %q, want it to name chat 99", err)
	}
	if recorded := listErrors(t, database, "tool", 10); len(recorded) != 0 {
		t.Errorf("errors = %+v, want none left behind", recorded)
	}
}

func TestAddToUnknownChatNamesTheChat(t *testing.T) {
	database := openStore(t)
	message := chats.Message{ChatID: 99, Role: "tool", CreatedAt: chatStart}
	calls := map[string]func() error{
		"AddMessage": func() error {
			_, err := chats.AddMessage(t.Context(), database, message)
			return err
		},
		"AddMessageWithMemory": func() error {
			_, err := chats.AddMessageWithMemory(t.Context(), database, message, memories.Change{})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); err == nil || !strings.Contains(err.Error(), "chat 99") {
			t.Errorf("%s error = %v, want it to name chat 99", name, err)
		}
	}
}
