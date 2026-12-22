package syncer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// Sync outcomes, as stored in sync_log.outcome.
const (
	outcomeDone    = "done"   // every detail row succeeded
	outcomeFailed  = "failed" // a detail row failed, or the sync was interrupted
	outcomeStopped = "stopped_by_user"
)

// result is one item type's result in a sync (a sync_log_detail row).
// (false, false) is a failure that counts toward the daily limit; retry
// marks a failure that doesn't (a throttle, a stop, a restart).
type result struct {
	success bool
	retry   bool
}

// startSync adds a sync_log row started at at, and one failed detail row per
// item type, in one transaction. It returns the sync's id.
func startSync(ctx context.Context, database *db.DB, trigger string, catchup bool, at time.Time, itemTypes []string) (int64, error) {
	var id int64
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(
			ctx,
			`INSERT INTO sync_log (started_at, trigger, catchup) VALUES (?, ?, ?) RETURNING id`,
			db.FormatTime(at),
			trigger,
			catchup,
		).Scan(&id)
		if err != nil {
			return err
		}
		for _, itemType := range itemTypes {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO sync_log_detail (sync_id, item_type) VALUES (?, ?)`,
				id,
				itemType,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("start sync: %w", err)
	}
	return id, nil
}

// setResult stores itemType's result in sync syncID.
func setResult(ctx context.Context, database *db.DB, syncID int64, itemType string, outcome result) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`UPDATE sync_log_detail SET success = ?, retry = ? WHERE sync_id = ? AND item_type = ?`,
		outcome.success,
		outcome.retry,
		syncID,
		itemType,
	)
	if err != nil {
		return fmt.Errorf("set %s result of sync %d: %w", itemType, syncID, err)
	}
	return nil
}

// retryFailed marks every failed row of sync syncID as retry, so they don't
// count toward the daily limit.
func retryFailed(ctx context.Context, database *db.DB, syncID int64) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`UPDATE sync_log_detail SET retry = TRUE WHERE sync_id = ? AND success = FALSE`,
		syncID,
	)
	if err != nil {
		return fmt.Errorf("retry failed rows of sync %d: %w", syncID, err)
	}
	return nil
}

// finishSync ends sync syncID at at with outcome. errorID is the errors row
// that ended it, 0 for none.
func finishSync(ctx context.Context, database *db.DB, syncID int64, outcome string, at time.Time, errorID int64) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var startedAt string
		err := tx.QueryRowContext(ctx, `SELECT started_at FROM sync_log WHERE id = ?`, syncID).Scan(&startedAt)
		if err != nil {
			return err
		}
		started, err := db.ParseTime(startedAt)
		if err != nil {
			return err
		}
		var endedBy sql.NullInt64
		if errorID != 0 {
			endedBy = sql.NullInt64{Int64: errorID, Valid: true}
		}
		_, err = tx.ExecContext(
			ctx,
			`UPDATE sync_log SET ended_at = ?, duration_ms = ?, outcome = ?, error_id = ? WHERE id = ?`,
			db.FormatTime(at),
			at.Sub(started).Milliseconds(),
			outcome,
			endedBy,
			syncID,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("finish sync %d: %w", syncID, err)
	}
	return nil
}

// getPreviousSync returns the newest sync_log row. Only one run exists at a
// time, so at startup it is the only one that can be unfinished.
func getPreviousSync(ctx context.Context, database *db.DB) (id int64, ended bool, found bool, err error) {
	var endedAt sql.NullString
	err = database.SQL().QueryRowContext(
		ctx,
		`SELECT id, ended_at FROM sync_log ORDER BY id DESC LIMIT 1`,
	).Scan(&id, &endedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, fmt.Errorf("previous sync: %w", err)
	}
	return id, endedAt.Valid, true, nil
}

// typeHistory is what the planner needs to know about one item type.
type typeHistory struct {
	// lastCatchup is when the newest catch-up where this type succeeded
	// started; zero if none.
	lastCatchup time.Time
	// permanentFailsToday counts this type's newest catch-up rows today that
	// failed for good, stopping at the first other row.
	permanentFailsToday int
}

// getTypeHistory reads itemType's history; dayStart is the instant today
// began.
func getTypeHistory(ctx context.Context, database *db.DB, itemType string, dayStart time.Time) (typeHistory, error) {
	var history typeHistory
	var lastCatchup sql.NullString
	err := database.SQL().QueryRowContext(
		ctx,
		`
		SELECT MAX(sync_log.started_at)
		FROM sync_log JOIN sync_log_detail ON sync_log_detail.sync_id = sync_log.id
		WHERE sync_log.catchup AND sync_log_detail.item_type = ? AND sync_log_detail.success`,
		itemType,
	).Scan(&lastCatchup)
	if err != nil {
		return typeHistory{}, fmt.Errorf("%s history: %w", itemType, err)
	}
	if history.lastCatchup, err = db.ParseTime(lastCatchup.String); err != nil {
		return typeHistory{}, fmt.Errorf("%s history: %w", itemType, err)
	}

	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT sync_log_detail.success, sync_log_detail.retry
		FROM sync_log JOIN sync_log_detail ON sync_log_detail.sync_id = sync_log.id
		WHERE sync_log.catchup AND sync_log_detail.item_type = ? AND sync_log.started_at >= ?
		ORDER BY sync_log.started_at DESC, sync_log.id DESC`,
		itemType,
		db.FormatTime(dayStart),
	)
	today, err := db.ScanAll(rows, err, func(rows *sql.Rows) (row result, err error) {
		err = rows.Scan(&row.success, &row.retry)
		return row, err
	})
	if err != nil {
		return typeHistory{}, fmt.Errorf("%s history today: %w", itemType, err)
	}
	for _, row := range today {
		if row != (result{}) {
			break
		}
		history.permanentFailsToday++
	}
	return history, nil
}

// lastSync is what chat and the status route know about the last sync.
type lastSync struct {
	id int64 // the newest sync; 0 if none
	// endAt is when the newest ended sync whose rows all succeeded ended;
	// zero if none.
	endAt time.Time
	done  bool // the newest sync ended and all its rows succeeded
}

// getLastSync reads the last sync's id, whether it succeeded, and when the
// last successful sync ended. Run refreshes (activity_refresh) don't count.
func getLastSync(ctx context.Context, database *db.DB) (lastSync, error) {
	var last lastSync
	var endedAt sql.NullString
	var failedRows int
	err := database.SQL().QueryRowContext(
		ctx,
		`
		SELECT id, ended_at,
			(SELECT COUNT(*) FROM sync_log_detail WHERE sync_id = sync_log.id AND NOT success)
		FROM sync_log WHERE trigger <> ? ORDER BY id DESC LIMIT 1`,
		triggerActivityRefresh,
	).Scan(&last.id, &endedAt, &failedRows)
	if errors.Is(err, sql.ErrNoRows) {
		return lastSync{}, nil
	}
	if err != nil {
		return lastSync{}, fmt.Errorf("last sync: %w", err)
	}
	last.done = endedAt.Valid && failedRows == 0

	var successEnd sql.NullString
	err = database.SQL().QueryRowContext(
		ctx,
		`
		SELECT MAX(ended_at) FROM sync_log
		WHERE ended_at IS NOT NULL AND trigger <> ?
			AND NOT EXISTS (SELECT 1 FROM sync_log_detail WHERE sync_id = sync_log.id AND NOT success)`,
		triggerActivityRefresh,
	).Scan(&successEnd)
	if err != nil {
		return lastSync{}, fmt.Errorf("last successful sync: %w", err)
	}
	if last.endAt, err = db.ParseTime(successEnd.String); err != nil {
		return lastSync{}, fmt.Errorf("last successful sync: %w", err)
	}
	return last, nil
}
