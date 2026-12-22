package garminsync

import (
	"context"
	"errors"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// healthChunk stores healthType for chunk, unless Garmin refuses to provide it.
func (run *syncRun) healthChunk(ctx context.Context, healthType, item string, chunk span) error {
	if run.refused[healthType] {
		// Keep the skipped days in the history to fetch later, such as an
		// added year fetched while the type is refused.
		return RefuseFrom(ctx, run.database, healthType, formatDay(chunk.from))
	}
	from, to := chunk.request()
	days, err := health.FetchDays(ctx, run.garmin, healthType, from, to)
	if errors.Is(err, garminconnect.ErrForbidden) && ctx.Err() == nil {
		run.log.Warn("garmin sync: Garmin refuses this data type; skipping it", "type", healthType, "err", err)
		return run.refuse(ctx, healthType, chunk.from)
	}
	if err != nil {
		return run.failed(ctx, phaseHealth, item, err)
	}
	for _, day := range days {
		if err := health.UpsertDay(ctx, run.database, healthType, day.Day, day.Raw); err != nil {
			return err
		}
		run.savedDays[day.Day] = true
	}
	run.worker.markAvailable(healthType)
	return DeleteFailure(ctx, run.database, item)
}
