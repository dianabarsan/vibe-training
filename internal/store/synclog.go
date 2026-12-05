package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// MaxAttempts is how many failed attempts an item gets before it is skipped.
const MaxAttempts = 3

// RecordFailure counts one more failed attempt at item, keeping the latest
// reason, and returns the attempts so far. At MaxAttempts the item is skipped.
func (store *Store) RecordFailure(ctx context.Context, item, reason string) (attempts int, err error) {
	err = store.db.QueryRowContext(ctx, `
		INSERT INTO sync_failures (item, attempts, reason) VALUES (?, 1, ?)
		ON CONFLICT (item) DO UPDATE SET
			attempts = sync_failures.attempts + 1,
			reason = excluded.reason
		RETURNING attempts`,
		item, reason).Scan(&attempts)
	if err != nil {
		return 0, fmt.Errorf("record failure of %s: %w", item, err)
	}
	return attempts, nil
}

// ClearFailure forgets item's failures, after it succeeds.
func (store *Store) ClearFailure(ctx context.Context, item string) error {
	if _, err := store.db.ExecContext(ctx, `DELETE FROM sync_failures WHERE item = ?`, item); err != nil {
		return fmt.Errorf("clear failure of %s: %w", item, err)
	}
	return nil
}

// SkippedItems returns how many items reached MaxAttempts.
func (store *Store) SkippedItems(ctx context.Context) (int, error) {
	var count int
	if err := store.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sync_failures WHERE attempts >= ?`, MaxAttempts).Scan(&count); err != nil {
		return 0, fmt.Errorf("count skipped items: %w", err)
	}
	return count, nil
}

// ResetSkipped gives every skipped item one more attempt: one more failure
// skips it again.
func (store *Store) ResetSkipped(ctx context.Context) error {
	if _, err := store.db.ExecContext(ctx,
		`UPDATE sync_failures SET attempts = ? WHERE attempts >= ?`,
		MaxAttempts-1, MaxAttempts); err != nil {
		return fmt.Errorf("reset skipped items: %w", err)
	}
	return nil
}

// RetryableItems returns the failed items starting with prefix that have
// fewer than MaxAttempts attempts, in order. Item keys end in a YYYY-MM-DD
// day, so the order is by day. prefix must not contain the LIKE wildcards %
// and _.
func (store *Store) RetryableItems(ctx context.Context, prefix string) ([]string, error) {
	rows, err := store.db.QueryContext(ctx,
		`SELECT item FROM sync_failures WHERE item LIKE ? AND attempts < ? ORDER BY item`,
		prefix+"%", MaxAttempts)
	items, err := scanAll(rows, err, func(rows *sql.Rows) (item string, err error) {
		return item, rows.Scan(&item)
	})
	if err != nil {
		return nil, fmt.Errorf("retryable items: %w", err)
	}
	return items, nil
}

// ClearFailures forgets every failed item starting with prefix, skipped or
// not, and returns the earliest of them ("" if none). prefix must not
// contain the LIKE wildcards % and _.
func (store *Store) ClearFailures(ctx context.Context, prefix string) (earliest string, err error) {
	err = store.inTx(ctx, func(tx *sql.Tx) error {
		var item sql.NullString
		if err := tx.QueryRowContext(ctx,
			`SELECT MIN(item) FROM sync_failures WHERE item LIKE ?`, prefix+"%").Scan(&item); err != nil {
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

// Event is one sync log row: a throttle or a failed attempt.
type Event struct {
	At time.Time
	// Kind is "throttled" or "failed".
	Kind          string
	Phase         string
	Item          string
	Attempt       int
	RequestsSoFar int
	Reason        string
}

// LogEvent appends event to the sync log.
func (store *Store) LogEvent(ctx context.Context, event Event) error {
	_, err := store.db.ExecContext(ctx, `
		INSERT INTO sync_log (at, kind, phase, item, attempt, requests_so_far, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		formatTime(event.At), event.Kind, event.Phase, event.Item, event.Attempt, event.RequestsSoFar, event.Reason)
	if err != nil {
		return fmt.Errorf("log %s event: %w", event.Kind, err)
	}
	return nil
}

// Events returns up to limit sync log rows, newest first. limit must be
// positive.
func (store *Store) Events(ctx context.Context, limit int) ([]Event, error) {
	if err := checkLimit(limit); err != nil {
		return nil, fmt.Errorf("sync log: %w", err)
	}
	events, err := store.events(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("sync log: %w", err)
	}
	return events, nil
}

func (store *Store) events(ctx context.Context, limit int) ([]Event, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT at, kind, phase, item, attempt, requests_so_far, reason
		FROM sync_log ORDER BY at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	var events []Event
	for rows.Next() {
		var event Event
		var at string
		if err := rows.Scan(&at, &event.Kind, &event.Phase, &event.Item, &event.Attempt, &event.RequestsSoFar, &event.Reason); err != nil {
			return nil, err
		}
		if event.At, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("event time: %w", err)
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
