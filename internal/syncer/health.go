package syncer

import (
	"context"
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// fetchHealth fetches healthType for the days from to to (both included) in
// one request and stores each day Garmin sent.
func (run *run) fetchHealth(ctx context.Context, healthType string, from, to time.Time) error {
	days, err := health.FetchDays(ctx, run.garmin, healthType, from, to)
	if err != nil {
		return run.failed(ctx, healthType, 0, err)
	}
	for _, day := range days {
		if err := health.UpsertDay(ctx, run.database, healthType, day.Day, day.Raw); err != nil {
			return run.failed(ctx, healthType, 0, errStore{err})
		}
	}
	return nil
}
