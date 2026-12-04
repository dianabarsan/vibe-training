package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Progress is how far the backfill and syncs have got, saved after each item
// so a restart resumes where it stopped.
type Progress struct {
	// BackfillFrom is the oldest day the backfill covers, YYYY-MM-DD.
	BackfillFrom string
	// ActivitiesDoneTo and HealthDoneTo are the newest day fetched in each
	// phase, YYYY-MM-DD; "" means not started.
	ActivitiesDoneTo string
	HealthDoneTo     string
	// LastSyncAt is when the last sync finished; zero means never.
	LastSyncAt time.Time
}

// GetProgress returns the saved progress, or the zero Progress if none.
func (s *Store) GetProgress(ctx context.Context) (Progress, error) {
	var p Progress
	var last string
	err := s.db.QueryRowContext(ctx, `
		SELECT backfill_from, activities_done_to, health_done_to, last_sync_at
		FROM sync_progress WHERE id = 1`,
	).Scan(&p.BackfillFrom, &p.ActivitiesDoneTo, &p.HealthDoneTo, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, nil
	}
	if err != nil {
		return Progress{}, fmt.Errorf("get progress: %w", err)
	}
	if p.LastSyncAt, err = parseTime(last); err != nil {
		return Progress{}, fmt.Errorf("get progress: last sync time: %w", err)
	}
	return p, nil
}

// SetProgress saves p, replacing the previous progress.
func (s *Store) SetProgress(ctx context.Context, p Progress) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to, last_sync_at)
		VALUES (1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			backfill_from = excluded.backfill_from,
			activities_done_to = excluded.activities_done_to,
			health_done_to = excluded.health_done_to,
			last_sync_at = excluded.last_sync_at`,
		p.BackfillFrom, p.ActivitiesDoneTo, p.HealthDoneTo, formatTime(p.LastSyncAt))
	if err != nil {
		return fmt.Errorf("set progress: %w", err)
	}
	return nil
}
