package history

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// Types of searchable piece.
const (
	TypeUserMessage   = "user_message"
	TypeModelReply    = "model_reply"
	TypeMemoryArchive = "memory_archive"
)

// DateLayout is the layout of documents.date and memory entry dates.
const DateLayout = time.DateTime

// Piece is one searchable piece of past talk.
type Piece struct {
	ID     int64
	Type   string
	Date   string // local "YYYY-MM-DD HH:MM:SS", "" when undated
	Approx bool
	Text   string
	LinkID int64 // the message id, or the memory_archive row id
	ChatID int64 // message pieces only; 0 for memory_archive
}

// Embedded is the embedding of one piece, as the worker saves it.
type Embedded struct {
	ID         int64
	Vector     []byte // float32 little-endian
	Model      string
	At         time.Time
	Tokens     int
	DurationMS int
}

// Add stores one piece, not yet embedded, in the caller's transaction, so
// the piece is kept only when the caller's row is.
func Add(ctx context.Context, tx *sql.Tx, piece Piece) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO documents (type, date, approx, text, link_id) VALUES (?, ?, ?, ?, ?)`,
		piece.Type,
		nullableText(piece.Date),
		piece.Approx,
		piece.Text,
		piece.LinkID,
	)
	if err != nil {
		return fmt.Errorf("insert %s piece: %w", piece.Type, err)
	}
	return nil
}

// AddArchivePieces writes a memory_archive piece for every row of the
// memory_archive table with an id above afterID, in the caller's transaction.
func AddArchivePieces(ctx context.Context, tx *sql.Tx, afterID int64) error {
	rows, err := tx.QueryContext(
		ctx,
		`SELECT id, key, type, text, archive_reason, date, approx FROM memory_archive WHERE id > ? ORDER BY id`,
		afterID,
	)
	pieces, err := db.ScanAll(rows, err, func(rows *sql.Rows) (Piece, error) {
		var (
			piece                   Piece
			key, memoryType, reason string
			date                    sql.NullString
		)
		err := rows.Scan(&piece.LinkID, &key, &memoryType, &piece.Text, &reason, &date, &piece.Approx)
		piece.Type, piece.Date = TypeMemoryArchive, date.String
		piece.Text = memoryPieceText(key, memoryType, piece.Text, reason)
		return piece, err
	})
	if err != nil {
		return fmt.Errorf("read archived entries: %w", err)
	}
	for _, piece := range pieces {
		if err := Add(ctx, tx, piece); err != nil {
			return err
		}
	}
	return nil
}

// memoryPieceText reads "key (fact): text", with ". Reason: ..." when the
// entry was archived with a reason (why it was replaced or removed).
func memoryPieceText(key, memoryType, text, reason string) string {
	label := strings.ReplaceAll(memoryType, "_", " ")
	piece := fmt.Sprintf("%s (%s): %s", key, label, text)
	if reason != "" {
		piece += ". Reason: " + reason
	}
	return piece
}

const pendingWhere = `embedded_at = '' OR embedding_model <> ?`

// GetPendingPieces returns up to limit pieces that have no embedding from model,
// oldest first.
func GetPendingPieces(ctx context.Context, database *db.DB, model string, limit int) ([]Piece, error) {
	pieces, err := queryPieces(
		ctx,
		database,
		`SELECT d.id, d.type, d.date, d.approx, d.text, d.link_id, m.chat_id
		FROM documents d LEFT JOIN messages m ON d.type <> ? AND m.id = d.link_id
		WHERE `+pendingWhere+` ORDER BY d.id LIMIT ?`,
		TypeMemoryArchive,
		model,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("pending documents: %w", err)
	}
	return pieces, nil
}

func queryPieces(ctx context.Context, database *db.DB, query string, args ...any) ([]Piece, error) {
	rows, err := database.SQL().QueryContext(ctx, query, args...)
	return db.ScanAll(rows, err, func(rows *sql.Rows) (Piece, error) {
		var piece Piece
		err := ScanPiece(rows, &piece)
		return piece, err
	})
}

// ScanPiece reads the Piece columns of the current row, then extra.
func ScanPiece(rows *sql.Rows, piece *Piece, extra ...any) error {
	var (
		date   sql.NullString
		chatID sql.NullInt64
	)
	dest := append(
		[]any{&piece.ID, &piece.Type, &date, &piece.Approx, &piece.Text, &piece.LinkID, &chatID},
		extra...,
	)
	if err := rows.Scan(dest...); err != nil {
		return err
	}
	piece.Date, piece.ChatID = date.String, chatID.Int64
	return nil
}

// SaveEmbeddings stores every embedding in one transaction.
func SaveEmbeddings(ctx context.Context, database *db.DB, embedded []Embedded) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		for _, item := range embedded {
			_, err := tx.ExecContext(
				ctx,
				`UPDATE documents SET embedding = ?, embedding_model = ?, embedded_at = ?, embed_tokens = ?,
					embed_duration_ms = ? WHERE id = ?`,
				item.Vector,
				item.Model,
				db.FormatTime(item.At),
				item.Tokens,
				item.DurationMS,
				item.ID,
			)
			if err != nil {
				return fmt.Errorf("document %d: %w", item.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save embeddings: %w", err)
	}
	return nil
}

// GetEmbeddingCounts returns how many pieces have an embedding from model and how many
// do not.
func GetEmbeddingCounts(ctx context.Context, database *db.DB, model string) (embedded, pending int, err error) {
	err = database.SQL().QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(CASE WHEN `+pendingWhere+` THEN 0 ELSE 1 END), 0),
			COALESCE(SUM(CASE WHEN `+pendingWhere+` THEN 1 ELSE 0 END), 0) FROM documents`,
		model,
		model,
	).Scan(&embedded, &pending)
	if err != nil {
		return 0, 0, fmt.Errorf("count documents: %w", err)
	}
	return embedded, pending, nil
}

// nullableText stores "" as NULL.
func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
