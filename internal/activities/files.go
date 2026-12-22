package activities

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// FetchFile downloads activity id's file, as Garmin sends it (zipped). A
// file larger than MaxFITBytes is refused. Garmin's errors come back as they
// are.
func FetchFile(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]byte, error) {
	file := &limitedBuffer{}
	err := garmin.DownloadActivity(ctx, id, file)
	if file.tooLarge {
		return nil, fmt.Errorf("file of activity %d is larger than %d bytes", id, MaxFITBytes)
	}
	if err != nil {
		return nil, err
	}
	return file.Bytes(), nil
}

// limitedBuffer keeps up to MaxFITBytes; past that it fails the write and
// marks tooLarge.
type limitedBuffer struct {
	bytes.Buffer
	tooLarge bool
}

func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	if buffer.Len()+len(data) > MaxFITBytes {
		buffer.tooLarge = true
		return 0, errTooLarge
	}
	return buffer.Buffer.Write(data)
}

var errTooLarge = errors.New("activity file too large")

// NeedsFile reports whether activity id is a stored run whose file was never
// read into splits since it was stored or last changed: no splits and no
// no-splits mark (Upsert clears both on a change; ReplaceSplits sets one).
// Such a run's download failed or was never reached. A file kept from before
// a change doesn't count: the new download replaces it.
func NeedsFile(ctx context.Context, database *db.DB, id int64) (bool, error) {
	var count int
	err := database.SQL().QueryRowContext(
		ctx,
		`
		SELECT COUNT(*) FROM activities a
		WHERE a.id = ? AND `+runningFilter+` AND NOT a.no_splits
			AND NOT EXISTS (SELECT 1 FROM splits s WHERE s.activity_id = a.id)`,
		id,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("does activity %d need a file: %w", id, err)
	}
	return count > 0, nil
}
