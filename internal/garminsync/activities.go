package garminsync

import (
	"encoding/json"
	"strings"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
)

// runningMarker is the substring every Garmin running type key contains
// (running, trail_running, treadmill_running, track_running).
const runningMarker = "running"

// IsRun reports whether a Garmin activity type key is a kind of run.
func IsRun(typeKey string) bool {
	return strings.Contains(typeKey, runningMarker)
}

// Activity is one Garmin activity with the fields the app reads directly.
// Raw keeps Garmin's original JSON so later stages can derive more.
type Activity struct {
	ID int64
	// StartLocal is the local wall-clock start; its offset is kept.
	StartLocal time.Time
	// Day is the local calendar day, YYYY-MM-DD.
	Day     string
	TypeKey string
	// TypeID is Garmin's id for TypeKey; ParentTypeID is its parent type's id.
	// ParentTypeKey is the key of the stored activity whose TypeID is
	// ParentTypeID, empty when none is stored (strength_training's parent 29).
	// The store fills it when writing; a value passed to UpsertActivity is ignored.
	TypeID        int64
	ParentTypeID  int64
	ParentTypeKey string
	Name          string
	DistanceM     float64
	DurationS     float64
	AvgHR         float64
	Raw           json.RawMessage
}

// toActivity converts a Garmin activity for the store.
func toActivity(activity garminconnect.Activity, location *time.Location) Activity {
	start := localStart(activity, location)
	return Activity{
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
