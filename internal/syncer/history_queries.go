package syncer

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// historyRow is one item type's progress in one fetch history request (a
// fetch_history row). Rows are kept for good.
type historyRow struct {
	id         int64 // fetch_history_id: the request time, ms since 1970
	itemType   string
	from       time.Time
	to         time.Time
	checkpoint time.Time // the next day to fetch
	ended      bool      // ended_at is set: the request finished
}

// startFetchHistory adds a request made at at: one row per item type, each
// starting at from. Earlier requests stay.
func startFetchHistory(ctx context.Context, database *db.DB, at, from, to time.Time) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		for _, itemType := range itemTypes {
			_, err := tx.ExecContext(
				ctx,
				`
				INSERT INTO fetch_history (fetch_history_id, item_type, from_day, to_day, checkpoint)
				VALUES (?, ?, ?, ?, ?)`,
				at.UnixMilli(),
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

// getHistory returns the rows of the newest request, in itemTypes order;
// none when no request was ever made.
func getHistory(ctx context.Context, database *db.DB) ([]historyRow, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT fetch_history_id, item_type, from_day, to_day, checkpoint, ended_at IS NOT NULL
		FROM fetch_history
		WHERE fetch_history_id = (SELECT MAX(fetch_history_id) FROM fetch_history)`,
	)
	stored, err := db.ScanAll(rows, err, func(rows *sql.Rows) (historyRow, error) {
		var row historyRow
		var from, to, checkpoint string
		if err := rows.Scan(&row.id, &row.itemType, &from, &to, &checkpoint, &row.ended); err != nil {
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

// setCheckpoint records the next day itemType fetches in request id.
func setCheckpoint(ctx context.Context, database *db.DB, id int64, itemType string, checkpoint time.Time) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`UPDATE fetch_history SET checkpoint = ? WHERE fetch_history_id = ? AND item_type = ?`,
		formatDay(checkpoint),
		id,
		itemType,
	)
	if err != nil {
		return fmt.Errorf("set %s fetch history checkpoint: %w", itemType, err)
	}
	return nil
}

// finishFetchHistory, in one transaction, adds a done catch-up sync_log row
// (trigger fetch_history) dated at local midnight starting to, with a
// succeeded detail row per item type, and marks request id ended at endAt.
// The next sync catches up from to.
func finishFetchHistory(ctx context.Context, database *db.DB, id int64, endAt, to time.Time, location *time.Location) error {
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
		_, err = tx.ExecContext(
			ctx,
			`UPDATE fetch_history SET ended_at = ? WHERE fetch_history_id = ?`,
			db.FormatTime(endAt),
			id,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("finish fetch history: %w", err)
	}
	return nil
}
