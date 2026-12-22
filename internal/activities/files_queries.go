package activities

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// StoreFile stores zipped, downloaded at at, as activityID's file, replacing
// any stored one, and splits as its only splits, in one transaction: the file
// and the splits stay in sync. A nil zipped stores NULL (Garmin rejected the
// download).
func StoreFile(ctx context.Context, database *db.DB, activityID int64, zipped []byte, at time.Time, splits []Split) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx,
			`
			INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (?, ?, ?)
			ON CONFLICT (activity_id) DO UPDATE SET
				file = excluded.file,
				downloaded_at = excluded.downloaded_at`,
			activityID,
			zipped,
			db.FormatTime(at),
		); err != nil {
			return err
		}
		return replaceSplits(ctx, tx, activityID, splits)
	})
	if err != nil {
		return fmt.Errorf("store file of activity %d: %w", activityID, err)
	}
	return nil
}

// RemoveFile deletes activityID's stored file and splits, and clears its
// no-splits mark: the activity is no longer a run.
func RemoveFile(ctx context.Context, database *db.DB, activityID int64) error {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		if err := setNoSplits(ctx, tx, activityID, false); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM activity_files WHERE activity_id = ?`, activityID)
		return err
	})
	if err != nil {
		return fmt.Errorf("remove file of activity %d: %w", activityID, err)
	}
	return nil
}

// StoredFile returns activityID's stored file, or nil when there is none (no
// row, or a NULL file from a rejected download).
func StoredFile(ctx context.Context, database *db.DB, activityID int64) ([]byte, error) {
	var file []byte
	err := database.SQL().QueryRowContext(ctx, `SELECT file FROM activity_files WHERE activity_id = ?`, activityID).Scan(&file)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read file of activity %d: %w", activityID, err)
	}
	return file, nil
}
