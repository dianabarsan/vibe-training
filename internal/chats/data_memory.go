package chats

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// The memory writes of the remember and forget tools. They sit in chat's data
// file, not in the memory feature, so a tool row and its memory change are
// saved in one transaction and the archived entry keeps the id of the message
// that replaced it. This is a known exception to "writes go through the
// table's owner": see docs/future-issues.md (refactor plan question P2).

// archivedByModel marks an entry the model replaced or forgot.
const archivedByModel = "model"

func insertMemory(ctx context.Context, tx *sql.Tx, memory memories.Memory) error {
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
// db.ErrNotFound when none matches.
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
		memories.SourceChat,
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
	_, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE source = ? AND `+where, memories.SourceChat, arg)
	return err
}

// chatEntry archives and deletes the chat entry matching where; nothing
// matching is fine.
func (archive archiveRow) chatEntry(ctx context.Context, tx *sql.Tx, where string, arg any) error {
	if err := archive.copyChatEntry(ctx, tx, where, arg); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	return archive.deleteChatEntry(ctx, tx, where, arg)
}
