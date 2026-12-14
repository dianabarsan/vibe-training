// Package errorlog owns the errors table: every error in the app, by type.
// Other features add errors through Add, inside their own transaction when
// the error belongs with a row they save. Their queries may still join the
// table to read it.
//
// errorlog imports no other package of the app: db calls Add inside its
// transactions, so importing db would be a cycle.
package errorlog

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// timeLayout is db's stored time format: fixed-width UTC, so instants sort as
// text. TestAddStoresTimeLikeDB keeps the two the same.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// Error is one row of the errors table.
type Error struct {
	ID int64
	At time.Time
	// Type is "tool", "model", "sync" or "embedding".
	Type string
	// Code is a short label when known, such as "throttled" or "http_429".
	Code    string
	Message string
	// Detail is free text (raw body, JSON); debug tools parse it, SQL never.
	Detail   string
	ToolName string
	// LinkID is the id of the row the error belongs to (a sync or a message,
	// by Type); 0 means none.
	LinkID int64
}

// Querier is a *sql.DB or a *sql.Tx.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Add stores record through querier and returns its id. record.ID is
// ignored. Pass the caller's *sql.Tx to save the error with the row it
// belongs to, all or nothing.
func Add(ctx context.Context, querier Querier, record Error) (int64, error) {
	var at string
	if !record.At.IsZero() {
		at = record.At.UTC().Format(timeLayout)
	}

	var id int64
	err := querier.QueryRowContext(
		ctx,
		`
		INSERT INTO errors (at, type, link_id, tool_name, code, message, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		at,
		record.Type,
		sql.NullInt64{Int64: record.LinkID, Valid: record.LinkID != 0},
		record.ToolName,
		record.Code,
		record.Message,
		record.Detail,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("record %s error: %w", record.Type, err)
	}
	return id, nil
}

// Recent returns up to limit errors of errorType, newest first. limit must be
// positive.
func Recent(ctx context.Context, querier Querier, errorType string, limit int) ([]Error, error) {
	if limit < 1 {
		return nil, fmt.Errorf("errors: limit %d must be positive", limit)
	}

	rows, err := querier.QueryContext(
		ctx,
		`
		SELECT id, at, type, link_id, tool_name, code, message, detail
		FROM errors WHERE type = ? ORDER BY at DESC, id DESC LIMIT ?`,
		errorType,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("errors of type %s: %w", errorType, err)
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters

	var found []Error
	for rows.Next() {
		row, err := scanError(rows)
		if err != nil {
			return nil, fmt.Errorf("errors of type %s: %w", errorType, err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("errors of type %s: %w", errorType, err)
	}
	return found, nil
}

func scanError(rows *sql.Rows) (Error, error) {
	var row Error
	var at string
	var link sql.NullInt64
	if err := rows.Scan(&row.ID, &at, &row.Type, &link, &row.ToolName, &row.Code, &row.Message, &row.Detail); err != nil {
		return Error{}, err
	}
	row.LinkID = link.Int64

	if at == "" {
		return row, nil
	}
	var err error
	if row.At, err = time.Parse(timeLayout, at); err != nil {
		return Error{}, fmt.Errorf("error time: %w", err)
	}
	return row, nil
}
