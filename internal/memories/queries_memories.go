package memories

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
)

// Where a memory entry came from, and what it is.
const (
	SourceBlock   = "block"
	SourceChat    = "chat"
	KindFact      = "fact"
	KindCoachNote = "coach_note"
)

// Who archived an entry.
const (
	archivedByModel = "model"
	archivedByMe    = "me"
)

// Memory is one entry. AboutMeID and MessageID are 0 when there is none.
type Memory struct {
	ID                   int64
	Key, Kind, Source    string
	Text, Reason         string
	AboutMeID, MessageID int64
	// Date is local "YYYY-MM-DD HH:MM:SS"; "" when the entry is undated.
	Date   string
	Approx bool
}

// Change is what one remember or forget call does.
type Change struct {
	// Remember is the new chat entry; the store sets its MessageID.
	Remember *Memory
	// Forget is the key of the chat entry to forget.
	Forget string
	// Reason becomes the archive_reason of the archived row.
	Reason string
}

// MemoryEdit is the user's change to a chat entry.
type MemoryEdit struct {
	Text, Reason, Date, ArchiveReason string
	Approx                            bool
}

const memoryColumns = `id, key, kind, source, text, reason, about_me_id, message_id, date, approx`

// Memories returns every entry, sorted by source, then key.
func Memories(ctx context.Context, database *db.DB) ([]Memory, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT `+memoryColumns+` FROM memories ORDER BY source, key`,
	)
	entries, err := db.ScanAll(rows, err, scanMemory)
	if err != nil {
		return nil, fmt.Errorf("memories: %w", err)
	}
	return entries, nil
}

func scanMemory(rows *sql.Rows) (Memory, error) {
	var memory Memory
	var aboutMeID, messageID sql.NullInt64
	var date sql.NullString
	err := rows.Scan(
		&memory.ID,
		&memory.Key,
		&memory.Kind,
		&memory.Source,
		&memory.Text,
		&memory.Reason,
		&aboutMeID,
		&messageID,
		&date,
		&memory.Approx,
	)
	memory.AboutMeID, memory.MessageID, memory.Date = aboutMeID.Int64, messageID.Int64, date.String
	return memory, err
}

func insertMemory(ctx context.Context, tx *sql.Tx, memory Memory) error {
	_, err := tx.ExecContext(
		ctx,
		`
		INSERT INTO memories (key, kind, source, text, reason, about_me_id, message_id, date, approx)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		memory.Key,
		memory.Kind,
		memory.Source,
		memory.Text,
		memory.Reason,
		nullableID(memory.AboutMeID),
		nullableID(memory.MessageID),
		nullableText(memory.Date),
		memory.Approx,
	)
	return err
}

func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// EditMemory archives the chat entry id as it was, then updates its text,
// reason, date and approx in place. The entry no longer points at a message:
// the user wrote it, not the model. A block entry or unknown id is ErrNotFound.
func EditMemory(ctx context.Context, database *db.DB, id int64, edit MemoryEdit, at time.Time) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		archive := archiveRow{by: archivedByMe, reason: edit.ArchiveReason, at: at}
		if err := archive.copyChatEntry(ctx, tx, `id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`UPDATE memories SET text = ?, reason = ?, date = ?, approx = ?, message_id = NULL WHERE id = ?`,
			edit.Text,
			edit.Reason,
			nullableText(edit.Date),
			edit.Approx,
			id,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("edit memory %d: %w", id, err)
	}
	return nil
}

// DeleteMemory archives and deletes the chat entry id. A block entry or
// unknown id is ErrNotFound.
func DeleteMemory(ctx context.Context, database *db.DB, id int64, at time.Time) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		archive := archiveRow{by: archivedByMe, at: at}
		if err := archive.copyChatEntry(ctx, tx, `id = ?`, id); err != nil {
			return err
		}
		return archive.deleteChatEntry(ctx, tx, `id = ?`, id)
	})
	if err != nil {
		return fmt.Errorf("delete memory %d: %w", id, err)
	}
	return nil
}

// archiveRow is how a chat entry goes to memory_archive: who did it, why,
// when, and the message that replaced it (0 = none).
type archiveRow struct {
	by         string
	reason     string
	at         time.Time
	replacedBy int64
}

// copyChatEntry copies the chat entries matching where (one condition, one
// argument) to the archive and writes their memory_archive pieces. It returns
// ErrNotFound when none matches.
func (archive archiveRow) copyChatEntry(ctx context.Context, tx *sql.Tx, where string, arg any) error {
	var lastID int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM memory_archive`).Scan(&lastID)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(
		ctx,
		`
		INSERT INTO memory_archive (key, kind, source, text, reason, about_me_id, message_id, date, approx,
			archived_at, archived_by, archive_reason, replaced_by_message_id)
		SELECT key, kind, source, text, reason, about_me_id, message_id, date, approx, ?, ?, ?, ?
		FROM memories WHERE source = ? AND `+where,
		db.FormatTime(archive.at),
		archive.by,
		archive.reason,
		nullableID(archive.replacedBy),
		SourceChat,
		arg,
	)
	if err != nil {
		return err
	}
	copied, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if copied == 0 {
		return db.ErrNotFound
	}
	return history.AddArchivePieces(ctx, tx, lastID)
}

func (archive archiveRow) deleteChatEntry(ctx context.Context, tx *sql.Tx, where string, arg any) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE source = ? AND `+where, SourceChat, arg)
	return err
}

// nullableID stores 0 as NULL, for ids that point at another table.
func nullableID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}
