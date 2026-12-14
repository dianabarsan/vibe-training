package garminsync

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// healthChunk stores kind for chunk, unless Garmin refuses to provide it.
func (run *syncRun) healthChunk(ctx context.Context, kind, item string, chunk span) error {
	if run.refused[kind] {
		// Keep the skipped days in the history to fetch later, such as an
		// added year fetched while the kind is refused.
		return run.database.RefuseFrom(ctx, kind, formatDay(chunk.from))
	}
	from, to := chunk.request()
	days, err := run.fetchHealth(ctx, kind, from, to)
	if errors.Is(err, garminconnect.ErrForbidden) && ctx.Err() == nil {
		run.log.Warn("garmin sync: Garmin refuses this data type; skipping it", "kind", kind, "err", err)
		return run.refuse(ctx, kind, chunk.from)
	}
	if err != nil {
		return run.failed(ctx, phaseHealth, item, err)
	}
	for _, day := range days {
		if err := run.database.UpsertHealthDay(ctx, kind, day.day, day.raw); err != nil {
			return err
		}
		run.savedDays[day.day] = true
	}
	run.worker.markAvailable(kind)
	return run.database.ClearFailure(ctx, item)
}

// healthKinds are the health data types fetched, in order.
var healthKinds = []string{db.KindDaily, db.KindSleep, db.KindHRV, db.KindVO2Max}

// healthDay is one day of one health kind, as Garmin sent it.
type healthDay struct {
	day string
	raw json.RawMessage
}

// fetchHealth fetches kind for [from, to], skipping entries without a date.
func (run *syncRun) fetchHealth(ctx context.Context, kind string, from, to time.Time) ([]healthDay, error) {
	switch kind {
	case db.KindDaily:
		list, err := run.garmin.Dailies(ctx, from, to)
		return healthDays(list, err, func(daily garminconnect.DailySummary) string { return daily.CalendarDate })
	case db.KindSleep:
		list, err := run.garmin.Sleep(ctx, from, to)
		return healthDays(list, err, func(sleep garminconnect.Sleep) string { return sleep.CalendarDate })
	case db.KindHRV:
		list, err := run.garmin.HRV(ctx, from, to)
		return healthDays(list, err, func(hrv garminconnect.HRVSummary) string { return hrv.CalendarDate })
	default: // db.KindVO2Max
		list, err := run.garmin.VO2Max(ctx, from, to)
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
func healthDays[Entry interface{ Raw() json.RawMessage }](list []Entry, err error, dayOf func(Entry) string) ([]healthDay, error) {
	if err != nil {
		return nil, err
	}
	out := make([]healthDay, 0, len(list))
	for _, entry := range list {
		if day := dayOf(entry); day != "" {
			out = append(out, healthDay{day, entry.Raw()})
		}
	}
	return out, nil
}
