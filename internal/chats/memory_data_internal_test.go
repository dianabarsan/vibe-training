package chats

import (
	"database/sql"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

var archiveAt = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// archived is one memory_archive row, the columns the tests check.
type archived struct {
	key, text, source, by, reason string
	replacedBy, messageID         sql.NullInt64
	at                            string
}

func archiveRows(t *testing.T, database *db.DB) []archived {
	t.Helper()
	rows, err := database.SQL().QueryContext(
		t.Context(),
		`SELECT key, text, source, archived_by, archive_reason, replaced_by_message_id, message_id, archived_at
		FROM memory_archive ORDER BY id`,
	)
	if err != nil {
		t.Fatalf("query archive: %v", err)
	}
	defer rows.Close()
	var found []archived
	for rows.Next() {
		var row archived
		err := rows.Scan(&row.key, &row.text, &row.source, &row.by, &row.reason, &row.replacedBy, &row.messageID, &row.at)
		if err != nil {
			t.Fatalf("scan archive: %v", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("archive rows: %v", err)
	}
	return found
}

func rememberEntry(t *testing.T, database *db.DB, chatID int64, key, text, reason string) Message {
	t.Helper()
	message, err := AddMessageWithMemory(
		t.Context(), database,
		Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: archiveAt},
		memories.Change{Remember: &memories.Memory{Key: key, Type: memories.TypeFact, Text: text}, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}

func newChat(t *testing.T, database *db.DB) int64 {
	t.Helper()
	conversation, _, err := CreateChat(t.Context(), database, "t", Message{Role: "user", CreatedAt: archiveAt})
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation.ID
}

func TestRememberArchivesReplaced(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	first := rememberEntry(t, database, chatID, "easy_target", "6:00/km", "")
	second := rememberEntry(t, database, chatID, "easy_target", "5:50/km", "pace improved")

	rows := archiveRows(t, database)
	if len(rows) != 1 {
		t.Fatalf("archive = %+v, want one row", rows)
	}
	row := rows[0]
	if row.text != "6:00/km" || row.by != "model" || row.reason != "pace improved" || row.source != memories.SourceChat {
		t.Errorf("archive row = %+v", row)
	}
	if row.replacedBy.Int64 != second.ID || row.messageID.Int64 != first.ID || row.at != db.FormatTime(archiveAt) {
		t.Errorf("archive links = %+v, want replaced by %d, from message %d", row, second.ID, first.ID)
	}
	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	if len(all) != 1 || all[0].Text != "5:50/km" || all[0].MessageID != second.ID {
		t.Errorf("memories = %+v, want the second entry from message %d", all, second.ID)
	}
}

func TestForgetArchivesAndDeletes(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	rememberEntry(t, database, chatID, "goal", "10k", "")
	forget, err := AddMessageWithMemory(
		t.Context(), database,
		Message{ChatID: chatID, Turn: 2, Role: "tool", CreatedAt: archiveAt},
		memories.Change{Forget: "goal", Reason: "race done"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "model" || rows[0].reason != "race done" ||
		rows[0].replacedBy.Int64 != forget.ID {
		t.Errorf("archive = %+v", rows)
	}
	if all, err := memories.GetMemories(t.Context(), database); err != nil || len(all) != 0 {
		t.Errorf("memories = %+v, %v, want none", all, err)
	}
}

func TestForgetUnknownKeyArchivesNothing(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	_, err := AddMessageWithMemory(
		t.Context(), database,
		Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: archiveAt},
		memories.Change{Forget: "nothing"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	if rows := archiveRows(t, database); len(rows) != 0 {
		t.Errorf("archive = %+v, want none", rows)
	}
}

func TestMemoryChangeWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"entry that can't be archived",
				"INSERT",
				"memory_archive",
				func(t *testing.T, database *db.DB) error {
					chatID := newChat(t, database)
					rememberEntry(t, database, chatID, "k", "x", "")
					_, err := AddMessageWithMemory(
						t.Context(), database,
						Message{ChatID: chatID, Role: "tool"},
						memories.Change{Forget: "k"},
					)
					return err
				},
			},
			{
				"message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *db.DB) error {
					_, err := AddMessageWithMemory(t.Context(), database, Message{ChatID: 1}, memories.Change{})
					return err
				},
			},
		},
	)
}
