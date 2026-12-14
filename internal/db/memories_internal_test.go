package db

import (
	"database/sql"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

var archiveAt = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// archived is one memory_archive row, the columns the tests check.
type archived struct {
	key, text, source, by, reason string
	replacedBy, messageID         sql.NullInt64
	at                            string
}

func archiveRows(t *testing.T, database *DB) []archived {
	t.Helper()
	rows, err := database.conn.QueryContext(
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

func rememberEntry(t *testing.T, database *DB, chatID int64, key, text, reason string) Message {
	t.Helper()
	message, err := database.AddMessageWithMemory(
		t.Context(),
		Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: archiveAt},
		MemoryChange{Remember: &Memory{Key: key, Kind: KindFact, Text: text}, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}

func newChat(t *testing.T, database *DB) int64 {
	t.Helper()
	chat, _, err := database.CreateChat(t.Context(), "t", Message{Role: "user", CreatedAt: archiveAt})
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return chat.ID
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
	if row.text != "6:00/km" || row.by != "model" || row.reason != "pace improved" || row.source != SourceChat {
		t.Errorf("archive row = %+v", row)
	}
	if row.replacedBy.Int64 != second.ID || row.messageID.Int64 != first.ID || row.at != FormatTime(archiveAt) {
		t.Errorf("archive links = %+v, want replaced by %d, from message %d", row, second.ID, first.ID)
	}
	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	if len(all) != 1 || all[0].Text != "5:50/km" || all[0].MessageID != second.ID {
		t.Errorf("memories = %+v, want the second entry from message %d", all, second.ID)
	}
}

func TestForgetArchivesAndDeletes(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	rememberEntry(t, database, chatID, "goal", "10k", "")
	forget, err := database.AddMessageWithMemory(
		t.Context(),
		Message{ChatID: chatID, Turn: 2, Role: "tool", CreatedAt: archiveAt},
		MemoryChange{Forget: "goal", Reason: "race done"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "model" || rows[0].reason != "race done" ||
		rows[0].replacedBy.Int64 != forget.ID {
		t.Errorf("archive = %+v", rows)
	}
	if all, err := database.Memories(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("memories = %+v, %v, want none", all, err)
	}
}

func TestForgetUnknownKeyArchivesNothing(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	_, err := database.AddMessageWithMemory(
		t.Context(),
		Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: archiveAt},
		MemoryChange{Forget: "nothing"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	if rows := archiveRows(t, database); len(rows) != 0 {
		t.Errorf("archive = %+v, want none", rows)
	}
}

func TestEditMemoryArchivesByMe(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	message := rememberEntry(t, database, chatID, "goal", "10k", "")
	before, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}

	edit := MemoryEdit{Text: "half marathon", Reason: "new goal", Date: "2026-12-09 10:00:00", ArchiveReason: "changed my mind"}
	if err := database.EditMemory(t.Context(), before[0].ID, edit, archiveAt); err != nil {
		t.Fatalf("EditMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "me" || rows[0].reason != "changed my mind" ||
		rows[0].replacedBy.Valid || rows[0].messageID.Int64 != message.ID {
		t.Errorf("archive = %+v", rows)
	}
	after, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	want := Memory{
		ID:     before[0].ID,
		Key:    "goal",
		Kind:   KindFact,
		Source: SourceChat,
		Text:   "half marathon",
		Reason: "new goal",
		Date:   "2026-12-09 10:00:00",
	}
	if len(after) != 1 || after[0] != want {
		t.Errorf("entry = %+v, want %+v", after, want)
	}
}

func TestDeleteMemoryArchives(t *testing.T) {
	database := openTestStore(t)
	chatID := newChat(t, database)
	rememberEntry(t, database, chatID, "goal", "10k", "")
	entries, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}

	if err := database.DeleteMemory(t.Context(), entries[0].ID, archiveAt); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "me" || rows[0].reason != "" || rows[0].replacedBy.Valid {
		t.Errorf("archive = %+v", rows)
	}
	if all, err := database.Memories(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("memories = %+v, %v, want none", all, err)
	}
}

func TestMemoryWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"about-me version that can't be saved",
				"INSERT",
				"about_me",
				func(t *testing.T, database *DB) error {
					_, err := database.AddAboutMe(t.Context(), "x", archiveAt)
					return err
				},
			},
			{
				"block entries that can't be cleared",
				"DELETE",
				"memories",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO memories (key, kind, source, text) VALUES ('k', 'fact', 'block', 'x')")
					_, err := database.AddAboutMe(t.Context(), "", archiveAt)
					return err
				},
			},
			{
				"split entry that can't be saved",
				"INSERT",
				"memories",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := database.WriteSplit(t.Context(), 1, []Memory{{Key: "k"}})
					return err
				},
			},
			{
				"split state that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := database.WriteSplit(t.Context(), 1, nil)
					return err
				},
			},
			{
				"split failure that can't be recorded",
				"INSERT",
				"errors",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := database.FailSplit(t.Context(), 1, errorlog.Error{})
					return err
				},
			},
			{
				"failed state that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := database.FailSplit(t.Context(), 1, errorlog.Error{})
					return err
				},
			},
			{
				"retry that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "UPDATE about_me SET split_status = 'failed'")
					return database.RetrySplit(t.Context())
				},
			},
			{
				"entry that can't be archived",
				"INSERT",
				"memory_archive",
				func(t *testing.T, database *DB) error {
					chatID := newChat(t, database)
					rememberEntry(t, database, chatID, "k", "x", "")
					_, err := database.AddMessageWithMemory(
						t.Context(),
						Message{ChatID: chatID, Role: "tool"},
						MemoryChange{Forget: "k"},
					)
					return err
				},
			},
			{
				"entry that can't be deleted",
				"DELETE",
				"memories",
				func(t *testing.T, database *DB) error {
					chatID := newChat(t, database)
					rememberEntry(t, database, chatID, "k", "x", "")
					return database.DeleteMemory(t.Context(), 1, archiveAt)
				},
			},
			{
				"entry that can't be edited",
				"UPDATE",
				"memories",
				func(t *testing.T, database *DB) error {
					chatID := newChat(t, database)
					rememberEntry(t, database, chatID, "k", "x", "")
					return database.EditMemory(t.Context(), 1, MemoryEdit{Text: "y"}, archiveAt)
				},
			},
			{
				"message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *DB) error {
					_, err := database.AddMessageWithMemory(t.Context(), Message{ChatID: 1}, MemoryChange{})
					return err
				},
			},
		},
	)
}

func TestMemoryReadsOnAClosedDatabaseAreReported(t *testing.T) {
	database := openTestStore(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reads := map[string]func() error{
		"NewestAboutMe":  func() error { _, err := database.NewestAboutMe(t.Context()); return err },
		"AboutMeVersion": func() error { _, err := database.AboutMeVersions(t.Context()); return err },
		"Memories":       func() error { _, err := database.Memories(t.Context()); return err },
		"RetrySplit":     func() error { return database.RetrySplit(t.Context()) },
	}
	for name, read := range reads {
		if err := read(); err == nil {
			t.Errorf("%s on a closed database succeeded", name)
		}
	}
}
