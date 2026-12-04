package garminsync

import (
	"encoding/json"
	"errors"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// healthChunk stores kind for c, unless Garmin refuses to provide it.
func (r *syncRun) healthChunk(kind, item string, c span) error {
	if r.refused[kind] {
		// Keep the skipped days in the history to fetch later, such as an
		// added year fetched while the kind is refused.
		return r.w.st.RefuseFrom(r.ctx, kind, formatDay(c.from))
	}
	from, to := c.request()
	days, err := r.fetchHealth(kind, from, to)
	if errors.Is(err, garminconnect.ErrForbidden) && r.ctx.Err() == nil {
		r.w.log.Warn("garmin sync: Garmin refuses this data type; skipping it", "kind", kind, "err", err)
		return r.refuse(kind, c.from)
	}
	if err != nil {
		return r.failed(phaseHealth, item, err)
	}
	for _, d := range days {
		if err := r.w.st.UpsertHealthDay(r.ctx, kind, d.day, d.raw); err != nil {
			return err
		}
	}
	r.w.markAvailable(kind)
	return r.w.st.ClearFailure(r.ctx, item)
}

// healthKinds are the health data types fetched, in order.
var healthKinds = []string{store.KindDaily, store.KindSleep, store.KindHRV, store.KindVO2Max}

// healthDay is one day of one health kind, as Garmin sent it.
type healthDay struct {
	day string
	raw json.RawMessage
}

// fetchHealth fetches kind for [from, to], skipping entries without a date.
func (r *syncRun) fetchHealth(kind string, from, to time.Time) ([]healthDay, error) {
	g, ctx := r.w.g, r.ctx
	switch kind {
	case store.KindDaily:
		list, err := g.Dailies(ctx, from, to)
		return healthDays(list, err, func(d garminconnect.DailySummary) string { return d.CalendarDate })
	case store.KindSleep:
		list, err := g.Sleep(ctx, from, to)
		return healthDays(list, err, func(s garminconnect.Sleep) string { return s.CalendarDate })
	case store.KindHRV:
		list, err := g.HRV(ctx, from, to)
		return healthDays(list, err, func(h garminconnect.HRVSummary) string { return h.CalendarDate })
	default: // store.KindVO2Max
		list, err := g.VO2Max(ctx, from, to)
		return healthDays(list, err, vo2MaxDate)
	}
}

// vo2MaxDate returns the day of a VO2 max entry, from whichever estimate it has.
func vo2MaxDate(v garminconnect.VO2MaxDay) string {
	switch {
	case v.Generic != nil:
		return v.Generic.CalendarDate
	case v.Cycling != nil:
		return v.Cycling.CalendarDate
	}
	return ""
}

// healthDays pairs each entry of list with its day.
func healthDays[T interface{ Raw() json.RawMessage }](list []T, err error, day func(T) string) ([]healthDay, error) {
	if err != nil {
		return nil, err
	}
	out := make([]healthDay, 0, len(list))
	for _, v := range list {
		if d := day(v); d != "" {
			out = append(out, healthDay{d, v.Raw()})
		}
	}
	return out, nil
}
