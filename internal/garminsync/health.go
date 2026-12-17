package garminsync

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// healthChunk stores healthType for chunk, unless Garmin refuses to provide it.
func (run *syncRun) healthChunk(ctx context.Context, healthType, item string, chunk span) error {
	if run.refused[healthType] {
		// Keep the skipped days in the history to fetch later, such as an
		// added year fetched while the type is refused.
		return RefuseFrom(ctx, run.database, healthType, formatDay(chunk.from))
	}
	from, to := chunk.request()
	days, err := FetchDays(ctx, run.garmin, healthType, from, to)
	if errors.Is(err, garminconnect.ErrForbidden) && ctx.Err() == nil {
		run.log.Warn("garmin sync: Garmin refuses this data type; skipping it", "type", healthType, "err", err)
		return run.refuse(ctx, healthType, chunk.from)
	}
	if err != nil {
		return run.failed(ctx, phaseHealth, item, err)
	}
	for _, day := range days {
		if err := UpsertHealthDay(ctx, run.database, healthType, day.Day, day.Raw); err != nil {
			return err
		}
		run.savedDays[day.Day] = true
	}
	run.worker.markAvailable(healthType)
	return ClearFailure(ctx, run.database, item)
}

// healthTypes are the health data types fetched, in order.
var healthTypes = []string{TypeDaily, TypeSleep, TypeHRV, TypeVO2Max}

// FetchDays fetches healthType for [from, to] from Garmin, skipping entries
// without a date. Garmin's error comes back unchanged, so the sync can tell a
// refusal, a throttle or a rejected key from other failures.
func FetchDays(ctx context.Context, garmin garminconnector.Garmin, healthType string, from, to time.Time) ([]HealthDay, error) {
	switch healthType {
	case TypeDaily:
		list, err := garmin.Dailies(ctx, from, to)
		return healthDays(list, err, func(daily garminconnect.DailySummary) string { return daily.CalendarDate })
	case TypeSleep:
		list, err := garmin.Sleep(ctx, from, to)
		return healthDays(list, err, func(sleep garminconnect.Sleep) string { return sleep.CalendarDate })
	case TypeHRV:
		list, err := garmin.HRV(ctx, from, to)
		return healthDays(list, err, func(hrv garminconnect.HRVSummary) string { return hrv.CalendarDate })
	default: // TypeVO2Max
		list, err := garmin.VO2Max(ctx, from, to)
		return healthDays(list, err, vo2MaxDate)
	}
}

// vo2MaxDate returns the day of a VO2 max entry, from whichever estimate it has.
func vo2MaxDate(entry garminconnect.VO2MaxDay) string {
	switch {
	case entry.Generic != nil:
		return entry.Generic.CalendarDate
	case entry.Cycling != nil:
		return entry.Cycling.CalendarDate
	}
	return ""
}

// healthDays pairs each entry of list with its day.
func healthDays[Entry interface{ Raw() json.RawMessage }](list []Entry, err error, dayOf func(Entry) string) ([]HealthDay, error) {
	if err != nil {
		return nil, err
	}
	out := make([]HealthDay, 0, len(list))
	for _, entry := range list {
		if day := dayOf(entry); day != "" {
			out = append(out, HealthDay{Day: day, Raw: entry.Raw()})
		}
	}
	return out, nil
}
