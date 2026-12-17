package memories

import (
	"database/sql"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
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

// seedChatEntry stores a chat with one tool message and a chat entry from it,
// as the remember tool leaves them, and returns the message id.
func seedChatEntry(t *testing.T, database *db.DB, key, text string) int64 {
	t.Helper()
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(t, database, "INSERT INTO messages (chat_id, seq, turn, round, role, created_at) VALUES (1, 1, 1, 0, 'tool', '')")
	execSQL(
		t,
		database,
		"INSERT INTO memories (key, kind, source, text, reason, message_id) VALUES ('"+key+"', 'fact', 'chat', '"+text+"', '', 1)",
	)
	return 1
}

func TestEditMemoryArchivesByMe(t *testing.T) {
	database := openTestStore(t)
	messageID := seedChatEntry(t, database, "goal", "10k")
	before, err := Memories(t.Context(), database)
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}

	edit := MemoryEdit{Text: "half marathon", Reason: "new goal", Date: "2026-12-09 10:00:00", ArchiveReason: "changed my mind"}
	if err := EditMemory(t.Context(), database, before[0].ID, edit, archiveAt); err != nil {
		t.Fatalf("EditMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "me" || rows[0].reason != "changed my mind" ||
		rows[0].replacedBy.Valid || rows[0].messageID.Int64 != messageID {
		t.Errorf("archive = %+v", rows)
	}
	after, err := Memories(t.Context(), database)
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
	seedChatEntry(t, database, "goal", "10k")
	entries, err := Memories(t.Context(), database)
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}

	if err := DeleteMemory(t.Context(), database, entries[0].ID, archiveAt); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "me" || rows[0].reason != "" || rows[0].replacedBy.Valid {
		t.Errorf("archive = %+v", rows)
	}
	if all, err := Memories(t.Context(), database); err != nil || len(all) != 0 {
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
				func(t *testing.T, database *db.DB) error {
					_, err := AddAboutMe(t.Context(), database, "x", archiveAt)
					return err
				},
			},
			{
				"block entries that can't be cleared",
				"DELETE",
				"memories",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO memories (key, kind, source, text) VALUES ('k', 'fact', 'block', 'x')")
					_, err := AddAboutMe(t.Context(), database, "", archiveAt)
					return err
				},
			},
			{
				"split entry that can't be saved",
				"INSERT",
				"memories",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := WriteSplit(t.Context(), database, 1, []Memory{{Key: "k"}})
					return err
				},
			},
			{
				"split state that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := WriteSplit(t.Context(), database, 1, nil)
					return err
				},
			},
			{
				"split failure that can't be recorded",
				"INSERT",
				"errors",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := FailSplit(t.Context(), database, 1, errorlog.Error{})
					return err
				},
			},
			{
				"failed state that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "INSERT INTO about_me (text, created_at, split_status) VALUES ('x', '', 'pending')")
					_, err := FailSplit(t.Context(), database, 1, errorlog.Error{})
					return err
				},
			},
			{
				"retry that can't be saved",
				"UPDATE",
				"about_me",
				func(t *testing.T, database *db.DB) error {
					execSQL(t, database, "UPDATE about_me SET split_status = 'failed'")
					return RetrySplit(t.Context(), database)
				},
			},
			{
				"entry that can't be deleted",
				"DELETE",
				"memories",
				func(t *testing.T, database *db.DB) error {
					seedChatEntry(t, database, "k", "x")
					return DeleteMemory(t.Context(), database, 1, archiveAt)
				},
			},
			{
				"entry that can't be edited",
				"UPDATE",
				"memories",
				func(t *testing.T, database *db.DB) error {
					seedChatEntry(t, database, "k", "x")
					return EditMemory(t.Context(), database, 1, MemoryEdit{Text: "y"}, archiveAt)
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
		"NewestAboutMe":  func() error { _, err := NewestAboutMe(t.Context(), database); return err },
		"AboutMeVersion": func() error { _, err := AboutMeVersions(t.Context(), database); return err },
		"Memories":       func() error { _, err := Memories(t.Context(), database); return err },
		"RetrySplit":     func() error { return RetrySplit(t.Context(), database) },
	}
	for name, read := range reads {
		if err := read(); err == nil {
			t.Errorf("%s on a closed database succeeded", name)
		}
	}
}

func TestArchivingOnABrokenDatabaseIsReported(t *testing.T) {
	database := openTestStore(t)
	execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
	execSQL(
		t,
		database,
		`INSERT INTO memories (key, kind, source, text, reason, approx) VALUES ('k', 'fact', 'chat', 't', '', 0)`,
	)
	execSQL(t, database, "DROP TABLE documents")

	if err := DeleteMemory(t.Context(), database, 1, time.Time{}); err == nil {
		t.Error("DeleteMemory without a documents table succeeded")
	}
}
