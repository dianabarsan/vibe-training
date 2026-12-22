package memories

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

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

func scanMemory(rows *sql.Rows) (Memory, error) {
	var memory Memory
	var aboutMeID, messageID sql.NullInt64
	var date sql.NullString
	err := rows.Scan(
		&memory.ID,
		&memory.Key,
		&memory.Type,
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

func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// nullableID stores 0 as NULL, for ids that point at another table.
func nullableID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}
