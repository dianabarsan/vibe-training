package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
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

// MemoryChange is what one remember or forget call does.
type MemoryChange struct {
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
func (database *DB) Memories(ctx context.Context) ([]Memory, error) {
	rows, err := database.conn.QueryContext(
		ctx,
		`SELECT `+memoryColumns+` FROM memories ORDER BY source, key`,
	)
	memories, err := ScanAll(rows, err, scanMemory)
	if err != nil {
		return nil, fmt.Errorf("memories: %w", err)
	}
	return memories, nil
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

// AddMessageWithMemory saves message like AddMessage and applies change in
// the same transaction, so a tool result never exists without its effect.
// Remember archives the chat entry it replaces and writes the new one; Forget
// archives and deletes the chat entry with the key, or changes nothing when
// there is none.
func (database *DB) AddMessageWithMemory(
	ctx context.Context,
	message Message,
	change MemoryChange,
) (Message, error) {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if message, err = appendMessage(ctx, tx, database.location, message); err != nil {
			return err
		}
		return applyMemoryChange(ctx, tx, message, change)
	})
	if err != nil {
		return Message{}, fmt.Errorf("add message to chat %d with memory: %w", message.ChatID, err)
	}
	message.CreatedAt = message.CreatedAt.UTC()
	return message, nil
}

func applyMemoryChange(ctx context.Context, tx *sql.Tx, message Message, change MemoryChange) error {
	key := change.Forget
	if change.Remember != nil {
		key = change.Remember.Key
	}
	archive := archiveRow{
		by:         archivedByModel,
		reason:     change.Reason,
		at:         message.CreatedAt,
		replacedBy: message.ID,
	}
	if err := archive.chatEntry(ctx, tx, `key = ?`, key); err != nil {
		return err
	}
	if change.Remember == nil {
		return nil
	}
	entry := *change.Remember
	entry.Source, entry.MessageID = SourceChat, message.ID
	return insertMemory(ctx, tx, entry)
}

// EditMemory archives the chat entry id as it was, then updates its text,
// reason, date and approx in place. The entry no longer points at a message:
// the user wrote it, not the model. A block entry or unknown id is ErrNotFound.
func (database *DB) EditMemory(ctx context.Context, id int64, edit MemoryEdit, at time.Time) error {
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
func (database *DB) DeleteMemory(ctx context.Context, id int64, at time.Time) error {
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
		FormatTime(archive.at),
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
		return ErrNotFound
	}
	return insertArchivePieces(ctx, tx, lastID)
}

func (archive archiveRow) deleteChatEntry(ctx context.Context, tx *sql.Tx, where string, arg any) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE source = ? AND `+where, SourceChat, arg)
	return err
}

// chatEntry archives and deletes the chat entry matching where; nothing
// matching is fine.
func (archive archiveRow) chatEntry(ctx context.Context, tx *sql.Tx, where string, arg any) error {
	if err := archive.copyChatEntry(ctx, tx, where, arg); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	return archive.deleteChatEntry(ctx, tx, where, arg)
}
