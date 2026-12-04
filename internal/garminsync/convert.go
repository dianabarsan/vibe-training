package garminsync

import (
	"encoding/json"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// toActivity converts a Garmin activity for the store.
func toActivity(a garminconnect.Activity, loc *time.Location) store.Activity {
	start := localStart(a, loc)
	return store.Activity{
		ID:         a.ID,
		StartLocal: start,
		Day:        start.Format(time.DateOnly),
		TypeKey:    a.Type.Key,
		Name:       a.Name,
		DistanceM:  a.Distance,
		DurationS:  a.Duration,
		AvgHR:      a.AverageHR,
		Raw:        a.Raw(),
	}
}

// localStart returns a's start on the local clock where it was recorded, so
// a 23:30 run counts on that day. Garmin sends that time without an offset
// as startTimeLocal; the offset is its difference from startTimeGMT. An
// activity without it is placed in loc.
func localStart(a garminconnect.Activity, loc *time.Location) time.Time {
	var aux struct {
		Local garminconnect.Timestamp `json:"startTimeLocal"`
	}
	if err := json.Unmarshal(a.Raw(), &aux); err != nil || aux.Local.IsZero() {
		return a.StartTime.In(loc)
	}
	offset := aux.Local.Sub(a.StartTime.Time)
	return a.StartTime.In(time.FixedZone("", int(offset/time.Second)))
}
