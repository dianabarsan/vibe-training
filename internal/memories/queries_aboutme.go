package memories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

// Split states of an about-me version.
const (
	SplitPending = "pending"
	SplitDone    = "done"
	SplitFailed  = "failed"
)

// ErrNotFailed is returned by RetrySplit when the newest version has not failed.
var ErrNotFailed = errors.New("the newest about-me version has not failed")

// AboutMe is one saved version of the about-me text.
type AboutMe struct {
	ID          int64
	Text        string
	CreatedAt   time.Time
	SplitStatus string
	// SplitError is errors.message, read with the row; "" unless failed.
	SplitError string
}

const aboutMeColumns = `about_me.id, about_me.text, about_me.created_at, about_me.split_status,
		COALESCE(errors.message, '')`

// AddAboutMe saves text as the newest version. A non-empty text starts
// pending, until its split is written. An empty text starts done and, in the
// same transaction, deletes the block entries: nothing is left to split.
func AddAboutMe(ctx context.Context, database *db.DB, text string, at time.Time) (AboutMe, error) {
	version := AboutMe{Text: text, CreatedAt: at.UTC(), SplitStatus: SplitPending}
	if text == "" {
		version.SplitStatus = SplitDone
	}
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(
			ctx,
			`INSERT INTO about_me (text, created_at, split_status) VALUES (?, ?, ?) RETURNING id`,
			version.Text,
			db.FormatTime(at),
			version.SplitStatus,
		).Scan(&version.ID)
		if err != nil || text != "" {
			return err
		}
		return deleteBlockEntries(ctx, tx)
	})
	if err != nil {
		return AboutMe{}, fmt.Errorf("add about-me version: %w", err)
	}
	return version, nil
}

func deleteBlockEntries(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE source = ?`, SourceBlock)
	return err
}

// NewestAboutMe returns the newest version, or ErrNotFound when there is none.
func NewestAboutMe(ctx context.Context, database *db.DB) (AboutMe, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT `+aboutMeColumns+`
		FROM about_me LEFT JOIN errors ON errors.id = about_me.split_error_id
		ORDER BY about_me.id DESC LIMIT 1`,
	)
	versions, err := db.ScanAll(rows, err, scanAboutMe)
	if err != nil {
		return AboutMe{}, fmt.Errorf("newest about-me version: %w", err)
	}
	if len(versions) == 0 {
		return AboutMe{}, fmt.Errorf("newest about-me version: %w", db.ErrNotFound)
	}
	return versions[0], nil
}

// AboutMeVersions returns every version, oldest first.
func AboutMeVersions(ctx context.Context, database *db.DB) ([]AboutMe, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT `+aboutMeColumns+`
		FROM about_me LEFT JOIN errors ON errors.id = about_me.split_error_id
		ORDER BY about_me.id`,
	)
	versions, err := db.ScanAll(rows, err, scanAboutMe)
	if err != nil {
		return nil, fmt.Errorf("about-me versions: %w", err)
	}
	return versions, nil
}

func scanAboutMe(rows *sql.Rows) (AboutMe, error) {
	var version AboutMe
	var created string
	err := rows.Scan(&version.ID, &version.Text, &created, &version.SplitStatus, &version.SplitError)
	if err != nil {
		return AboutMe{}, err
	}
	if version.CreatedAt, err = db.ParseTime(created); err != nil {
		return AboutMe{}, fmt.Errorf("about-me %d created_at: %w", version.ID, err)
	}
	return version, nil
}

// WriteSplit replaces every block entry with entries (kind fact, source
// block, from version versionID) and marks the version done. It does nothing
// and returns false unless versionID is the newest version: a split of an
// older text must not overwrite a newer one.
func WriteSplit(ctx context.Context, database *db.DB, versionID int64, entries []Memory) (bool, error) {
	written := false
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if written, err = isNewestAboutMe(ctx, tx, versionID); err != nil || !written {
			return err
		}
		if err := deleteBlockEntries(ctx, tx); err != nil {
			return err
		}
		for _, entry := range entries {
			entry.Kind, entry.Source, entry.AboutMeID, entry.MessageID = KindFact, SourceBlock, versionID, 0
			if err := insertMemory(ctx, tx, entry); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(
			ctx,
			`UPDATE about_me SET split_status = ?, split_error_id = NULL WHERE id = ?`,
			SplitDone,
			versionID,
		)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("write split of about-me %d: %w", versionID, err)
	}
	return written, nil
}

// FailSplit records failure as a model error of version versionID and marks
// it failed. Like WriteSplit, it does nothing and returns false unless
// versionID is the newest version.
func FailSplit(ctx context.Context, database *db.DB, versionID int64, failure errorlog.Error) (bool, error) {
	failed := false
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if failed, err = isNewestAboutMe(ctx, tx, versionID); err != nil || !failed {
			return err
		}
		failure.Type, failure.LinkID = "model", versionID
		errorID, err := errorlog.Add(ctx, tx, failure)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(
			ctx,
			`UPDATE about_me SET split_status = ?, split_error_id = ? WHERE id = ?`,
			SplitFailed,
			errorID,
			versionID,
		)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("fail split of about-me %d: %w", versionID, err)
	}
	return failed, nil
}

func isNewestAboutMe(ctx context.Context, tx *sql.Tx, versionID int64) (bool, error) {
	var newest int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM about_me`).Scan(&newest)
	return newest == versionID, err
}

// RetrySplit sets the newest version back to pending when it has failed, or
// returns ErrNotFailed.
func RetrySplit(ctx context.Context, database *db.DB) error {
	result, err := database.SQL().ExecContext(
		ctx,
		`UPDATE about_me SET split_status = ?, split_error_id = NULL
		WHERE split_status = ? AND id = (SELECT MAX(id) FROM about_me)`,
		SplitPending,
		SplitFailed,
	)
	if err != nil {
		return fmt.Errorf("retry split: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("retry split: %w", err)
	}
	if changed == 0 {
		return ErrNotFailed
	}
	return nil
}
