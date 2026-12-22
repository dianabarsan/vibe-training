package garminsync

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// MaxAttempts is how many failed attempts an item gets before it is skipped.
const MaxAttempts = 3

// RecordFailure counts one more failed attempt at item, keeping the latest
// reason, and returns the attempts so far. At MaxAttempts the item is skipped.
func RecordFailure(ctx context.Context, database *db.DB, item, reason string) (attempts int, err error) {
	err = database.SQL().QueryRowContext(
		ctx,
		`
		INSERT INTO sync_failures (item, attempts, reason) VALUES (?, 1, ?)
		ON CONFLICT (item) DO UPDATE SET
			attempts = sync_failures.attempts + 1,
			reason = excluded.reason
		RETURNING attempts`,
		item,
		reason,
	).Scan(&attempts)
	if err != nil {
		return 0, fmt.Errorf("record failure of %s: %w", item, err)
	}
	return attempts, nil
}

// DeleteFailure forgets item's failures, after it succeeds.
func DeleteFailure(ctx context.Context, database *db.DB, item string) error {
	if _, err := database.SQL().ExecContext(ctx, `DELETE FROM sync_failures WHERE item = ?`, item); err != nil {
		return fmt.Errorf("clear failure of %s: %w", item, err)
	}
	return nil
}

// GetSkippedItemCount returns how many items reached MaxAttempts.
func GetSkippedItemCount(ctx context.Context, database *db.DB) (int, error) {
	var count int
	if err := database.SQL().QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sync_failures WHERE attempts >= ?`,
		MaxAttempts,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count skipped items: %w", err)
	}
	return count, nil
}

// GetRetryableItems returns the failed items starting with prefix that have
// fewer than MaxAttempts attempts, in order. Item keys end in a YYYY-MM-DD
// day, so the order is by day. prefix must not contain the LIKE wildcards %
// and _.
func GetRetryableItems(ctx context.Context, database *db.DB, prefix string) ([]string, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT item FROM sync_failures WHERE item LIKE ? AND attempts < ? ORDER BY item`,
		prefix+"%",
		MaxAttempts,
	)
	items, err := db.ScanAll(rows, err, func(rows *sql.Rows) (item string, err error) {
		err = rows.Scan(&item)
		return item, err
	})
	if err != nil {
		return nil, fmt.Errorf("retryable items: %w", err)
	}
	return items, nil
}

// DeleteFailures forgets every failed item starting with prefix, skipped or
// not, and returns the earliest of them ("" if none). prefix must not
// contain the LIKE wildcards % and _.
func DeleteFailures(ctx context.Context, database *db.DB, prefix string) (earliest string, err error) {
	err = database.InTx(ctx, func(tx *sql.Tx) error {
		var item sql.NullString
		if err := tx.QueryRowContext(
			ctx,
			`SELECT MIN(item) FROM sync_failures WHERE item LIKE ?`,
			prefix+"%",
		).Scan(&item); err != nil {
			return err
		}
		earliest = item.String
		_, err := tx.ExecContext(ctx, `DELETE FROM sync_failures WHERE item LIKE ?`, prefix+"%")
		return err
	})
	if err != nil {
		return "", fmt.Errorf("clear failures %q: %w", prefix, err)
	}
	return earliest, nil
}

// GetGivenUpSplits returns the runs whose splits failed MaxAttempts times, so
// the splits phase can skip them.
func GetGivenUpSplits(ctx context.Context, database *db.DB) ([]int64, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT CAST(SUBSTR(item, ?) AS INTEGER) FROM sync_failures WHERE item LIKE ? AND attempts >= ? ORDER BY 1`,
		len(splitsItemPrefix)+1,
		splitsItemPrefix+"%",
		MaxAttempts,
	)
	ids, err := db.ScanAll(rows, err, func(rows *sql.Rows) (id int64, err error) {
		err = rows.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, fmt.Errorf("given-up splits: %w", err)
	}
	return ids, nil
}
