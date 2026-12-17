package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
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
	// ActivitiesExtendTo and HealthExtendTo are, while "Fetch another year"
	// is pending for the phase, the last day of the added history. Once the
	// phase has fetched up to it, its mark jumps to ActivitiesResumeAt or
	// HealthResumeAt, the mark it had before, so stored days aren't fetched
	// again. All "" when nothing is pending.
	ActivitiesExtendTo string
	ActivitiesResumeAt string
	HealthExtendTo     string
	HealthResumeAt     string
	// LastSyncAt is when the last complete sync started, the basis of the
	// next sync window; zero means never.
	LastSyncAt time.Time
	// LastSyncEnd is when the last complete sync ended; zero means never.
	LastSyncEnd time.Time
}

// GetProgress returns the saved progress, or the zero Progress if none.
func GetProgress(ctx context.Context, database *db.DB) (Progress, error) {
	var progress Progress
	var last, end string
	err := database.SQL().QueryRowContext(
		ctx,
		`
		SELECT backfill_from, activities_done_to, health_done_to,
			activities_extend_to, activities_resume_at, health_extend_to, health_resume_at, last_sync_at, last_sync_end
		FROM sync_progress WHERE id = 1`,
	).Scan(
		&progress.BackfillFrom,
		&progress.ActivitiesDoneTo,
		&progress.HealthDoneTo,
		&progress.ActivitiesExtendTo,
		&progress.ActivitiesResumeAt,
		&progress.HealthExtendTo,
		&progress.HealthResumeAt,
		&last,
		&end,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, nil
	}
	if err != nil {
		return Progress{}, fmt.Errorf("get progress: %w", err)
	}
	if progress.LastSyncAt, err = db.ParseTime(last); err != nil {
		return Progress{}, fmt.Errorf("get progress: last sync time: %w", err)
	}
	if progress.LastSyncEnd, err = db.ParseTime(end); err != nil {
		return Progress{}, fmt.Errorf("get progress: last sync end: %w", err)
	}
	return progress, nil
}

// SetProgress saves progress, replacing the previous progress.
func SetProgress(ctx context.Context, database *db.DB, progress Progress) error {
	_, err := database.SQL().ExecContext(
		ctx,
		`
		INSERT INTO sync_progress (id, backfill_from, activities_done_to, health_done_to,
			activities_extend_to, activities_resume_at, health_extend_to, health_resume_at, last_sync_at, last_sync_end)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			backfill_from = excluded.backfill_from,
			activities_done_to = excluded.activities_done_to,
			health_done_to = excluded.health_done_to,
			activities_extend_to = excluded.activities_extend_to,
			activities_resume_at = excluded.activities_resume_at,
			health_extend_to = excluded.health_extend_to,
			health_resume_at = excluded.health_resume_at,
			last_sync_at = excluded.last_sync_at,
			last_sync_end = excluded.last_sync_end`,
		progress.BackfillFrom,
		progress.ActivitiesDoneTo,
		progress.HealthDoneTo,
		progress.ActivitiesExtendTo,
		progress.ActivitiesResumeAt,
		progress.HealthExtendTo,
		progress.HealthResumeAt,
		db.FormatTime(progress.LastSyncAt),
		db.FormatTime(progress.LastSyncEnd),
	)
	if err != nil {
		return fmt.Errorf("set progress: %w", err)
	}
	return nil
}
