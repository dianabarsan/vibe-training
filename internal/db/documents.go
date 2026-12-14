package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Kinds of searchable piece.
const (
	KindUserMessage   = "user_message"
	KindModelReply    = "model_reply"
	KindMemoryArchive = "memory_archive"
)

// pieceDateLayout is the layout of documents.date and memory entry dates.
const pieceDateLayout = time.DateTime

// Document is one searchable piece of past talk.
type Document struct {
	ID     int64
	Kind   string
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

// Candidate is an embedded piece with its vector.
type Candidate struct {
	Document
	Vector []byte
}

// SearchFilter narrows SearchCandidates. The zero value keeps every piece.
type SearchFilter struct {
	Kind     string // "" = any
	From, To string // local YYYY-MM-DD; "" = open
	SkipChat int64  // pieces of this chat are left out; 0 = none
}

// insertPiece stores one piece, not yet embedded.
func insertPiece(ctx context.Context, tx *sql.Tx, piece Document) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO documents (kind, date, approx, text, link_id) VALUES (?, ?, ?, ?, ?)`,
		piece.Kind,
		nullableText(piece.Date),
		piece.Approx,
		piece.Text,
		piece.LinkID,
	)
	if err != nil {
		return fmt.Errorf("insert %s piece: %w", piece.Kind, err)
	}
	return nil
}

// insertMessagePiece writes the piece of message, if it has one: a user
// message, or a final reply (text, no tool calls, not an error).
func insertMessagePiece(ctx context.Context, tx *sql.Tx, location *time.Location, message Message) error {
	var kind string
	switch {
	case message.Role == "user":
		kind = KindUserMessage
	case message.Role == "assistant" && message.Content != "" && message.ToolCalls == "" && !message.IsError:
		kind = KindModelReply
	default:
		return nil
	}
	return insertPiece(ctx, tx, Document{
		Kind:   kind,
		Date:   message.CreatedAt.In(location).Format(pieceDateLayout),
		Text:   message.Content,
		LinkID: message.ID,
	})
}

// insertArchivePieces writes a memory_archive piece for every row of the
// memory_archive table with an id above afterID.
func insertArchivePieces(ctx context.Context, tx *sql.Tx, afterID int64) error {
	rows, err := tx.QueryContext(
		ctx,
		`SELECT id, key, kind, text, archive_reason, date, approx FROM memory_archive WHERE id > ? ORDER BY id`,
		afterID,
	)
	pieces, err := ScanAll(rows, err, func(rows *sql.Rows) (Document, error) {
		var (
			piece             Document
			key, kind, reason string
			date              sql.NullString
		)
		err := rows.Scan(&piece.LinkID, &key, &kind, &piece.Text, &reason, &date, &piece.Approx)
		piece.Kind, piece.Date = KindMemoryArchive, date.String
		piece.Text = memoryPieceText(key, kind, piece.Text, reason)
		return piece, err
	})
	if err != nil {
		return fmt.Errorf("read archived entries: %w", err)
	}
	for _, piece := range pieces {
		if err := insertPiece(ctx, tx, piece); err != nil {
			return err
		}
	}
	return nil
}

// memoryPieceText reads "key (fact): text", with ". Reason: ..." when the
// entry was archived with a reason (why it was replaced or removed).
func memoryPieceText(key, kind, text, reason string) string {
	label := strings.ReplaceAll(kind, "_", " ")
	piece := fmt.Sprintf("%s (%s): %s", key, label, text)
	if reason != "" {
		piece += ". Reason: " + reason
	}
	return piece
}

const pendingWhere = `embedded_at = '' OR embedding_model <> ?`

// PendingDocuments returns up to limit pieces that have no embedding from
// model, oldest first.
func (database *DB) PendingDocuments(ctx context.Context, model string, limit int) ([]Document, error) {
	pieces, err := database.queryDocuments(
		ctx,
		`SELECT d.id, d.kind, d.date, d.approx, d.text, d.link_id, m.chat_id
		FROM documents d LEFT JOIN messages m ON d.kind <> ? AND m.id = d.link_id
		WHERE `+pendingWhere+` ORDER BY d.id LIMIT ?`,
		KindMemoryArchive,
		model,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("pending documents: %w", err)
	}
	return pieces, nil
}

func (database *DB) queryDocuments(ctx context.Context, query string, args ...any) ([]Document, error) {
	rows, err := database.conn.QueryContext(ctx, query, args...)
	return ScanAll(rows, err, func(rows *sql.Rows) (Document, error) {
		var piece Document
		err := scanDocument(rows, &piece)
		return piece, err
	})
}

// queryCandidates runs query, whose columns are the Document ones followed by
// the embedding.
func (database *DB) queryCandidates(ctx context.Context, query string, args ...any) ([]Candidate, error) {
	rows, err := database.conn.QueryContext(ctx, query, args...)
	return ScanAll(rows, err, func(rows *sql.Rows) (Candidate, error) {
		var candidate Candidate
		err := scanDocument(rows, &candidate.Document, &candidate.Vector)
		return candidate, err
	})
}

// scanDocument reads the Document columns of the current row, then extra.
func scanDocument(rows *sql.Rows, piece *Document, extra ...any) error {
	var (
		date   sql.NullString
		chatID sql.NullInt64
	)
	dest := append(
		[]any{&piece.ID, &piece.Kind, &date, &piece.Approx, &piece.Text, &piece.LinkID, &chatID},
		extra...,
	)
	if err := rows.Scan(dest...); err != nil {
		return err
	}
	piece.Date, piece.ChatID = date.String, chatID.Int64
	return nil
}

// SaveEmbeddings stores every embedding in one transaction.
func (database *DB) SaveEmbeddings(ctx context.Context, embedded []Embedded) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		for _, item := range embedded {
			_, err := tx.ExecContext(
				ctx,
				`UPDATE documents SET embedding = ?, embedding_model = ?, embedded_at = ?, embed_tokens = ?,
					embed_duration_ms = ? WHERE id = ?`,
				item.Vector,
				item.Model,
				FormatTime(item.At),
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

// DocumentCounts returns how many pieces have an embedding from model and how
// many do not.
func (database *DB) DocumentCounts(ctx context.Context, model string) (embedded, pending int, err error) {
	err = database.conn.QueryRowContext(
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

// SearchCandidates returns the pieces embedded by model that pass filter.
func (database *DB) SearchCandidates(ctx context.Context, model string, filter SearchFilter) ([]Candidate, error) {
	query := `SELECT d.id, d.kind, d.date, d.approx, d.text, d.link_id, m.chat_id, d.embedding
		FROM documents d LEFT JOIN messages m ON d.kind <> ? AND m.id = d.link_id
		WHERE d.embedded_at <> '' AND d.embedding_model = ?`
	args := []any{KindMemoryArchive, model}
	if filter.Kind != "" {
		query += ` AND d.kind = ?`
		args = append(args, filter.Kind)
	}
	if filter.From != "" {
		query += ` AND d.date >= ?`
		args = append(args, filter.From+" 00:00:00")
	}
	if filter.To != "" {
		query += ` AND d.date <= ?`
		args = append(args, filter.To+" 23:59:59")
	}
	if filter.SkipChat != 0 {
		query += ` AND (m.chat_id IS NULL OR m.chat_id <> ?)`
		args = append(args, filter.SkipChat)
	}
	candidates, err := database.queryCandidates(ctx, query+` ORDER BY d.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("search candidates: %w", err)
	}
	return candidates, nil
}
