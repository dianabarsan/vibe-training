package chats

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
)

// The past-search query, here until search_past moves to search (refactor
// Task 13).

// candidate is an embedded piece with its vector.
type candidate struct {
	history.Piece
	Vector []byte
}

// searchFilter narrows searchCandidates. The zero value keeps every piece.
type searchFilter struct {
	Kind     string // "" = any
	From, To string // local YYYY-MM-DD; "" = open
	SkipChat int64  // pieces of this chat are left out; 0 = none
}

// searchCandidates returns the pieces embedded by model that pass filter.
func searchCandidates(ctx context.Context, database *db.DB, model string, filter searchFilter) ([]candidate, error) {
	query := `SELECT d.id, d.kind, d.date, d.approx, d.text, d.link_id, m.chat_id, d.embedding
		FROM documents d LEFT JOIN messages m ON d.kind <> ? AND m.id = d.link_id
		WHERE d.embedded_at <> '' AND d.embedding_model = ?`
	args := []any{history.KindMemoryArchive, model}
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
	candidates, err := queryCandidates(ctx, database, query+` ORDER BY d.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("search candidates: %w", err)
	}
	return candidates, nil
}

// queryCandidates runs query, whose columns are the Piece ones followed by
// the embedding.
func queryCandidates(ctx context.Context, database *db.DB, query string, args ...any) ([]candidate, error) {
	rows, err := database.SQL().QueryContext(ctx, query, args...)
	return db.ScanAll(rows, err, func(rows *sql.Rows) (candidate, error) {
		var found candidate
		err := history.ScanPiece(rows, &found.Piece, &found.Vector)
		return found, err
	})
}
