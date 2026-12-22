package activities

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// StoreFile stores zipped, downloaded at at, as activityID's file, replacing
// any stored one. A nil zipped stores NULL: Garmin rejected the download.
func StoreFile(ctx context.Context, database *db.DB, activityID int64, zipped []byte, at time.Time) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (?, ?, ?)
		ON CONFLICT (activity_id) DO UPDATE SET
			file = excluded.file,
			downloaded_at = excluded.downloaded_at`,
		activityID,
		zipped,
		db.FormatTime(at),
	)
	if err != nil {
		return fmt.Errorf("store file of activity %d: %w", activityID, err)
	}
	return nil
}

// MarkRejected stores a NULL file for activityID (Garmin rejected the
// download), keeping a file already stored.
func MarkRejected(ctx context.Context, database *db.DB, activityID int64, at time.Time) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (?, NULL, ?) ON CONFLICT (activity_id) DO NOTHING`,
		activityID,
		db.FormatTime(at),
	)
	if err != nil {
		return fmt.Errorf("mark file of activity %d rejected: %w", activityID, err)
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

// HasFile reports whether activityID has a stored file.
func HasFile(ctx context.Context, database *db.DB, activityID int64) (bool, error) {
	var count int
	err := database.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM activity_files WHERE activity_id = ?`, activityID).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("look up file of activity %d: %w", activityID, err)
	}
	return count > 0, nil
}
