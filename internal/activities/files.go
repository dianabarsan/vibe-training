package activities

import (
	"bytes"
	"context"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// FetchFile downloads activity id's file, as Garmin sends it (zipped).
// Garmin's errors come back as they are.
func FetchFile(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]byte, error) {
	var file bytes.Buffer
	if err := garmin.DownloadActivity(ctx, id, &file); err != nil {
		return nil, err
	}
	return file.Bytes(), nil
}

// NeedsFile reports whether activity id is a stored run with neither a stored
// file nor splits: a run whose download failed before. Runs that got splits
// before files were stored are left alone.
func NeedsFile(ctx context.Context, database *db.DB, id int64) (bool, error) {
	var count int
	err := database.SQL().QueryRowContext(
		ctx,
		`
		SELECT COUNT(*) FROM activities a
		WHERE a.id = ? AND `+runningFilter+`
			AND NOT EXISTS (SELECT 1 FROM activity_files f WHERE f.activity_id = a.id)
			AND NOT EXISTS (SELECT 1 FROM splits s WHERE s.activity_id = a.id)`,
		id,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("does activity %d need a file: %w", id, err)
	}
	return count > 0, nil
}
