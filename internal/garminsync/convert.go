package garminsync

import (
	"encoding/json"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// toActivity converts a Garmin activity for the store.
func toActivity(activity garminconnect.Activity, location *time.Location) store.Activity {
	start := localStart(activity, location)
	return store.Activity{
		ID:           activity.ID,
		StartLocal:   start,
		Day:          start.Format(time.DateOnly),
		TypeKey:      activity.Type.Key,
		TypeID:       int64(activity.Type.ID),
		ParentTypeID: int64(activity.Type.ParentID),
		Name:         activity.Name,
		DistanceM:    activity.Distance,
		DurationS:    activity.Duration,
		AvgHR:        activity.AverageHR,
		Raw:          activity.Raw(),
	}
}

// localStart returns activity's start on the local clock where it was recorded, so
// a 23:30 run counts on that day. Garmin sends that time without an offset
// as startTimeLocal; the offset is its difference from startTimeGMT. An
// activity without it is placed in location.
func localStart(activity garminconnect.Activity, location *time.Location) time.Time {
	var local struct {
		Local garminconnect.Timestamp `json:"startTimeLocal"`
	}
	if err := json.Unmarshal(activity.Raw(), &local); err != nil || local.Local.IsZero() {
		return activity.StartTime.In(location)
	}
	offset := local.Local.Sub(activity.StartTime.Time)
	return activity.StartTime.In(time.FixedZone("", int(offset/time.Second)))
}
