package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Error is one row of the errors table: every error in the app.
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

// RecordError stores record and returns its id. record.ID is ignored.
func (store *Store) RecordError(ctx context.Context, record Error) (int64, error) {
	id, err := insertError(ctx, store.db, record)
	if err != nil {
		return 0, fmt.Errorf("record %s error: %w", record.Type, err)
	}
	return id, nil
}

// rowQuerier is what insertError needs: a *sql.DB or a *sql.Tx.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// insertError stores record through querier and returns its id.
func insertError(ctx context.Context, querier rowQuerier, record Error) (int64, error) {
	var id int64
	err := querier.QueryRowContext(
		ctx,
		`
		INSERT INTO errors (at, type, link_id, tool_name, code, message, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		formatTime(record.At),
		record.Type,
		nullableID(record.LinkID),
		record.ToolName,
		record.Code,
		record.Message,
		record.Detail,
	).Scan(&id)
	return id, err
}

// Errors returns up to limit errors of errorType, newest first. limit must be
// positive.
func (store *Store) Errors(ctx context.Context, errorType string, limit int) ([]Error, error) {
	if err := checkLimit(limit); err != nil {
		return nil, fmt.Errorf("errors: %w", err)
	}
	rows, err := store.db.QueryContext(
		ctx,
		`
		SELECT id, at, type, link_id, tool_name, code, message, detail
		FROM errors WHERE type = ? ORDER BY at DESC, id DESC LIMIT ?`,
		errorType,
		limit,
	)
	found, err := scanAll(rows, err, scanError)
	if err != nil {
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
	var err error
	if row.At, err = parseTime(at); err != nil {
		return Error{}, fmt.Errorf("error time: %w", err)
	}
	return row, nil
}

// ErrorMessage returns the one-line message of error id, or ErrNotFound.
func (store *Store) ErrorMessage(ctx context.Context, id int64) (string, error) {
	var message string
	err := store.db.QueryRowContext(ctx, `SELECT message FROM errors WHERE id = ?`, id).Scan(&message)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("error %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("error %d message: %w", id, err)
	}
	return message, nil
}
