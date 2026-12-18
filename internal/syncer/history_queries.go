package syncer

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// historyRow is one item type's fetch history progress (a fetch_history row).
type historyRow struct {
	itemType   string
	from       time.Time
	to         time.Time
	checkpoint time.Time // the next day to fetch
}

// startFetchHistory replaces the fetch_history rows with one per item type,
// each starting at from.
func startFetchHistory(ctx context.Context, database *db.DB, from, to time.Time) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM fetch_history`); err != nil {
			return err
		}
		for _, itemType := range itemTypes {
			_, err := tx.ExecContext(
				ctx,
				`INSERT INTO fetch_history (item_type, from_day, to_day, checkpoint) VALUES (?, ?, ?, ?)`,
				itemType,
				formatDay(from),
				formatDay(to),
				formatDay(from),
			)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("start fetch history: %w", err)
	}
	return nil
}

// getHistory returns the fetch_history rows in itemTypes order.
func getHistory(ctx context.Context, database *db.DB) ([]historyRow, error) {
	rows, err := database.SQL().QueryContext(ctx, `SELECT item_type, from_day, to_day, checkpoint FROM fetch_history`)
	stored, err := db.ScanAll(rows, err, func(rows *sql.Rows) (historyRow, error) {
		var row historyRow
		var from, to, checkpoint string
		if err := rows.Scan(&row.itemType, &from, &to, &checkpoint); err != nil {
			return row, err
		}
		var err error
		if row.from, err = parseDay(from); err != nil {
			return row, err
		}
		if row.to, err = parseDay(to); err != nil {
			return row, err
		}
		row.checkpoint, err = parseDay(checkpoint)
		return row, err
	})
	if err != nil {
		return nil, fmt.Errorf("read fetch history: %w", err)
	}
	ordered := make([]historyRow, 0, len(stored))
	for _, itemType := range itemTypes {
		for _, row := range stored {
			if row.itemType == itemType {
				ordered = append(ordered, row)
			}
		}
	}
	return ordered, nil
}

// setCheckpoint records the next day itemType's fetch history fetches.
func setCheckpoint(ctx context.Context, database *db.DB, itemType string, checkpoint time.Time) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`UPDATE fetch_history SET checkpoint = ? WHERE item_type = ?`,
		formatDay(checkpoint),
		itemType,
	)
	if err != nil {
		return fmt.Errorf("set %s fetch history checkpoint: %w", itemType, err)
	}
	return nil
}

// finishFetchHistory, in one transaction, adds a done catch-up sync_log row
// (trigger fetch_history) dated at local midnight starting to, with a
// succeeded detail row per item type, then deletes every fetch_history row.
// The next sync catches up from to.
func finishFetchHistory(ctx context.Context, database *db.DB, to time.Time, location *time.Location) error {
	at := db.FormatTime(dayStart(to, location))
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var syncID int64
		err := tx.QueryRowContext(
			ctx,
			`
			INSERT INTO sync_log (started_at, ended_at, duration_ms, trigger, outcome, catchup)
			VALUES (?, ?, 0, ?, ?, TRUE)
			RETURNING id`,
			at,
			at,
			triggerFetchHistory,
			outcomeDone,
		).Scan(&syncID)
		if err != nil {
			return err
		}
		for _, itemType := range itemTypes {
			_, err := tx.ExecContext(
				ctx,
				`INSERT INTO sync_log_detail (sync_id, item_type, success, retry) VALUES (?, ?, TRUE, FALSE)`,
				syncID,
				itemType,
			)
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM fetch_history`)
		return err
	})
	if err != nil {
		return fmt.Errorf("finish fetch history: %w", err)
	}
	return nil
}
