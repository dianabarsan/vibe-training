package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// Sync is one row of the syncs table: a run of the Garmin sync.
type Sync struct {
	ID int64
	// StartedAt and EndedAt bound the run; EndedAt is zero while it is open.
	StartedAt, EndedAt time.Time
	Trigger            string
	FromDay, ToDay     string
	Outcome            string
	Activities         int
	HealthDays         int
	Splits             int
	// ErrorID is the errors row that ended the run; 0 means none.
	ErrorID int64
}

// SyncEnd is what FinishSync records about a run.
type SyncEnd struct {
	EndedAt        time.Time
	FromDay, ToDay string
	Outcome        string
	Activities     int
	HealthDays     int
	Splits         int
	ErrorID        int64
	// DurationUnknown leaves the duration empty, for a run whose real end
	// is not known: EndedAt is then only when the end was noticed.
	DurationUnknown bool
}

// StartSync opens a sync row started at at and returns its id.
func StartSync(ctx context.Context, database *db.DB, trigger string, at time.Time) (int64, error) {
	var id int64
	err := database.SQL().QueryRowContext(
		ctx,
		`INSERT INTO syncs (started_at, trigger) VALUES (?, ?) RETURNING id`,
		db.FormatTime(at),
		trigger,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("start sync: %w", err)
	}
	return id, nil
}

// FinishSync closes sync id with end and sets its duration from its start, unless end.DurationUnknown.
func FinishSync(ctx context.Context, database *db.DB, id int64, end SyncEnd) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var startedAt string
		if err := tx.QueryRowContext(ctx, `SELECT started_at FROM syncs WHERE id = ?`, id).Scan(&startedAt); err != nil {
			return err
		}
		started, err := db.ParseTime(startedAt)
		if err != nil {
			return err
		}
		var errorID sql.NullInt64
		if end.ErrorID != 0 {
			errorID = sql.NullInt64{Int64: end.ErrorID, Valid: true}
		}
		var duration sql.NullInt64
		if !end.DurationUnknown {
			duration = sql.NullInt64{Int64: end.EndedAt.Sub(started).Milliseconds(), Valid: true}
		}
		_, err = tx.ExecContext(
			ctx,
			`
			UPDATE syncs SET ended_at = ?, duration_ms = ?, from_day = ?, to_day = ?,
				activities = ?, health_days = ?, splits = ?, outcome = ?, error_id = ?
			WHERE id = ?`,
			db.FormatTime(end.EndedAt),
			duration,
			end.FromDay,
			end.ToDay,
			end.Activities,
			end.HealthDays,
			end.Splits,
			end.Outcome,
			errorID,
			id,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("finish sync %d: %w", id, err)
	}
	return nil
}

// OpenSyncs returns the ids of syncs that never ended, oldest first.
func OpenSyncs(ctx context.Context, database *db.DB) ([]int64, error) {
	rows, err := database.SQL().QueryContext(ctx, `SELECT id FROM syncs WHERE ended_at IS NULL ORDER BY id`)
	ids, err := db.ScanAll(rows, err, func(rows *sql.Rows) (id int64, err error) {
		err = rows.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, fmt.Errorf("open syncs: %w", err)
	}
	return ids, nil
}

// Syncs returns up to limit syncs, newest first. limit must be positive.
func Syncs(ctx context.Context, database *db.DB, limit int) ([]Sync, error) {
	if err := db.CheckLimit(limit); err != nil {
		return nil, fmt.Errorf("syncs: %w", err)
	}
	rows, err := database.SQL().QueryContext(
		ctx,
		`
		SELECT id, started_at, ended_at, trigger, from_day, to_day, activities, health_days, splits, outcome, error_id
		FROM syncs ORDER BY started_at DESC, id DESC LIMIT ?`,
		limit,
	)
	found, err := db.ScanAll(rows, err, scanSync)
	if err != nil {
		return nil, fmt.Errorf("syncs: %w", err)
	}
	return found, nil
}

func scanSync(rows *sql.Rows) (Sync, error) {
	var run Sync
	var startedAt string
	var endedAt sql.NullString
	var errorID sql.NullInt64
	if err := rows.Scan(
		&run.ID,
		&startedAt,
		&endedAt,
		&run.Trigger,
		&run.FromDay,
		&run.ToDay,
		&run.Activities,
		&run.HealthDays,
		&run.Splits,
		&run.Outcome,
		&errorID,
	); err != nil {
		return Sync{}, err
	}
	run.ErrorID = errorID.Int64
	var err error
	if run.StartedAt, err = db.ParseTime(startedAt); err != nil {
		return Sync{}, fmt.Errorf("sync start: %w", err)
	}
	if run.EndedAt, err = db.ParseTime(endedAt.String); err != nil {
		return Sync{}, fmt.Errorf("sync end: %w", err)
	}
	return run, nil
}

// LastSync returns the newest sync row, or the zero Sync when there is none.
// Only its ID and Outcome are read; Outcome is empty while the sync runs.
func LastSync(ctx context.Context, database *db.DB) (Sync, error) {
	var last Sync
	var outcome sql.NullString
	err := database.SQL().QueryRowContext(
		ctx,
		`SELECT id, outcome FROM syncs ORDER BY id DESC LIMIT 1`,
	).Scan(&last.ID, &outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return Sync{}, nil
	}
	if err != nil {
		return Sync{}, fmt.Errorf("last sync: %w", err)
	}
	last.Outcome = outcome.String
	return last, nil
}
