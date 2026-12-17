// Package activities owns the stored Garmin activities and their 1 km splits:
// fetching them from Garmin, storing them, and reading them back. It never
// touches the sync's bookkeeping; the sync calls it and handles failures.
package activities

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// runningMarker is the substring every Garmin running type key contains
// (running, trail_running, treadmill_running, track_running).
const runningMarker = "running"

// IsRun reports whether a Garmin activity type key is a type of run.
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
	// The store fills it when writing; a value passed to Upsert is ignored.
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

// Upsert inserts or updates activity. changed is true when activity
// is new or its distance, duration or type differ from the stored row. A
// changed activity loses its splits and its no-splits mark, so a run shows up
// again in GetRunsNeedingSplits and a former run keeps no splits. Its split
// failures are the sync's to clear.
func Upsert(ctx context.Context, database *db.DB, activity Activity) (changed bool, err error) {
	err = database.InTx(ctx, func(tx *sql.Tx) error {
		changed, err = hasActivityChanged(ctx, tx, activity)
		if err != nil {
			return err
		}
		if changed {
			if err := resetSplits(ctx, tx, activity.ID); err != nil {
				return err
			}
		}
		return writeActivity(ctx, tx, activity)
	})
	if err != nil {
		return false, fmt.Errorf("upsert activity %d: %w", activity.ID, err)
	}
	return changed, nil
}

// GetLatest returns up to limit activities, newest first, without Raw.
// limit must be positive.
func GetLatest(ctx context.Context, database *db.DB, limit int) ([]Activity, error) {
	if err := db.CheckLimit(limit); err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	acts, err := selectLatest(ctx, database, limit)
	if err != nil {
		return nil, fmt.Errorf("latest activities: %w", err)
	}
	return acts, nil
}

func scanActivity(rows *sql.Rows) (Activity, error) {
	return readActivity(rows)
}

// readActivity scans activityColumns, then extra destinations for any columns
// selected after them.
func readActivity(row interface{ Scan(...any) error }, extra ...any) (Activity, error) {
	var activity Activity
	var start string
	dest := append(
		[]any{
			&activity.ID,
			&start,
			&activity.Day,
			&activity.TypeKey,
			&activity.TypeID,
			&activity.ParentTypeID,
			&activity.ParentTypeKey,
			&activity.Name,
			&activity.DistanceM,
			&activity.DurationS,
			&activity.AvgHR,
		},
		extra...,
	)
	if err := row.Scan(dest...); err != nil {
		return Activity{}, err
	}
	var err error
	if activity.StartLocal, err = time.Parse(localLayout, start); err != nil {
		return Activity{}, fmt.Errorf("activity %d start: %w", activity.ID, err)
	}
	return activity, nil
}

// FetchActivities lists the activities Garmin has from from to to, converted.
// Garmin's error comes back as it is, so the sync can tell a throttle or a
// rejected key from other failures.
func FetchActivities(ctx context.Context, garmin garminconnector.Garmin, location *time.Location, from, to time.Time) ([]Activity, error) {
	list, err := garmin.Activities(ctx, from, to)
	if err != nil {
		return nil, err
	}
	activities := make([]Activity, 0, len(list))
	for _, activity := range list {
		activities = append(activities, toActivity(activity, location))
	}
	return activities, nil
}

// ReplaceBetween stores list as the activities from fromDay to toDay
// (inclusive): each is upserted and the others in the range are deleted.
// touched holds the IDs that changed or were deleted, whose split failures
// the sync clears. On an error, touched still holds the IDs changed before it,
// because those writes are kept.
func ReplaceBetween(ctx context.Context, database *db.DB, fromDay, toDay string, list []Activity) (touched []int64, err error) {
	keep := make([]int64, 0, len(list))
	for _, activity := range list {
		changed, err := Upsert(ctx, database, activity)
		if err != nil {
			return touched, err
		}
		if changed {
			touched = append(touched, activity.ID)
		}
		keep = append(keep, activity.ID)
	}
	deleted, err := deleteNotIn(ctx, database, fromDay, toDay, keep)
	if err != nil {
		return touched, err
	}
	return append(touched, deleted...), nil
}
