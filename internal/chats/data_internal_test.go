package chats

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

func TestChatWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"chat that can't be created",
				"INSERT",
				"chats",
				func(t *testing.T, database *db.DB) error {
					_, _, err := CreateChat(t.Context(), database, "t", Message{Role: "user"})
					return err
				},
			},
			{
				"first message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *db.DB) error {
					_, _, err := CreateChat(t.Context(), database, "t", Message{Role: "user"})
					return err
				},
			},
			{
				"message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *db.DB) error {
					_, err := AddMessage(t.Context(), database, Message{ChatID: 1, Role: "user"})
					return err
				},
			},
			{
				"chat time that can't be moved",
				"UPDATE",
				"chats",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
					_, err := AddMessage(t.Context(), database, Message{ChatID: 1, Role: "user"})
					return err
				},
			},
		},
	)
}

func TestChatReadsOnAClosedDatabaseAreReported(t *testing.T) {
	database := openTestStore(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ctx := t.Context()
	reads := map[string]func() error{
		"GetChats":    func() error { _, err := GetChats(ctx, database); return err },
		"Chat":        func() error { _, err := GetChat(ctx, database, 1); return err },
		"GetMessages": func() error { _, err := GetMessages(ctx, database, 1, 0); return err },
	}
	for name, read := range reads {
		if err := read(); err == nil {
			t.Errorf("%s on a closed database succeeded", name)
		}
	}
}

func TestCorruptChatRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad chat start",
				"INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', 'then', '')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetChats(t.Context(), database)
					return err
				},
			},
			{
				"bad chat last message",
				"INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', 'then')",
				func(t *testing.T, database *db.DB) error {
					_, err := GetChat(t.Context(), database, 1)
					return err
				},
			},
			{
				"bad message time",
				`INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '');
			INSERT INTO messages (chat_id, seq, turn, role, created_at) VALUES (1, 1, 1, 'user', 'then')`,
				func(t *testing.T, database *db.DB) error {
					_, err := GetMessages(t.Context(), database, 1, 0)
					return err
				},
			},
			{
				"bad about-me time",
				"INSERT INTO about_me (text, created_at, split_status) VALUES ('t', 'then', 'done')",
				func(t *testing.T, database *db.DB) error {
					_, err := memories.GetAboutMeVersions(t.Context(), database)
					return err
				},
			},
		},
	)
}

func TestMessageWithoutDocumentsTableIsReported(t *testing.T) {
	database := openTestStore(t)
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(t, database, "DROP TABLE documents")

	if _, err := AddMessage(t.Context(), database, Message{ChatID: 1, Role: "user"}); err == nil {
		t.Error("AddMessage without a documents table succeeded")
	}
}
