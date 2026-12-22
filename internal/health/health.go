package health

import (
	"context"
	"encoding/json"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// Types of daily health data, one stored day per type.
const (
	TypeDaily  = "daily"
	TypeSleep  = "sleep"
	TypeHRV    = "hrv"
	TypeVO2Max = "vo2max"
)

// Day is one day of one type of health data, as Garmin sent it and as stored.
type Day struct {
	Day string
	Raw json.RawMessage
}

// Types are the health data types fetched, in order.
var Types = []string{TypeDaily, TypeSleep, TypeHRV, TypeVO2Max}

// FetchDays fetches healthType for [from, to] from Garmin, skipping entries
// without a date. Garmin's error comes back unchanged, so the sync can tell a
// refusal, a throttle or a rejected key from other failures.
func FetchDays(ctx context.Context, garmin garminconnector.Garmin, healthType string, from, to time.Time) ([]Day, error) {
	switch healthType {
	case TypeDaily:
		list, err := garmin.Dailies(ctx, from, to)
		return toDays(list, err, func(daily garminconnect.DailySummary) string { return daily.CalendarDate })
	case TypeSleep:
		list, err := garmin.Sleep(ctx, from, to)
		return toDays(list, err, func(sleep garminconnect.Sleep) string { return sleep.CalendarDate })
	case TypeHRV:
		list, err := garmin.HRV(ctx, from, to)
		return toDays(list, err, func(hrv garminconnect.HRVSummary) string { return hrv.CalendarDate })
	default: // TypeVO2Max
		list, err := garmin.VO2Max(ctx, from, to)
		return toDays(list, err, vo2MaxDate)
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

// toDays pairs each entry of list with its day.
func toDays[Entry interface{ Raw() json.RawMessage }](list []Entry, err error, dayOf func(Entry) string) ([]Day, error) {
	if err != nil {
		return nil, err
	}
	out := make([]Day, 0, len(list))
	for _, entry := range list {
		if day := dayOf(entry); day != "" {
			out = append(out, Day{Day: day, Raw: entry.Raw()})
		}
	}
	return out, nil
}
