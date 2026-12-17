package garminsync_test

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestActivityDayFromLocalStartTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		list := decodeActivities(
			t,
			`{
  "activityId": 1,
  "activityType": {
    "typeKey": "running"
  },
  "startTimeLocal": "2026-12-03 23:30:00",
  "startTimeGMT": "2026-12-03 21:30:00",
  "distance": 5000,
  "duration": 1500
}`,
			`{
  "activityId": 2,
  "activityType": {
    "typeKey": "strength_training"
  },
  "startTimeGMT": "2026-12-03 23:30:00",
  "duration": 1500
}`,
		)
		zone := time.FixedZone("UTC+2", 2*60*60)
		worker := garminsync.New(
			harness.database,
			listGarmin{harness.fake, list},
			zone,
			slog.New(slog.DiscardHandler),
			harness.now,
		)

		harness.run(worker)

		acts, err := garminsync.LatestActivities(t.Context(), harness.database, 10)
		if err != nil || len(acts) != 2 {
			t.Fatalf("LatestActivities = %+v, %v", acts, err)
		}
		byID := map[int64]garminsync.Activity{acts[0].ID: acts[0], acts[1].ID: acts[1]}
		if activity := byID[1]; activity.Day != "2026-12-03" || activity.StartLocal.Format(time.RFC3339) != "2026-12-03T23:30:00+02:00" {
			t.Errorf("late run day %s, start %s; want Garmin's local 2026-12-03 23:30+02:00", activity.Day, activity.StartLocal)
		}
		if activity := byID[2]; activity.Day != "2026-12-04" || activity.StartLocal.Format(time.RFC3339) != "2026-12-04T01:30:00+02:00" {
			t.Errorf("activity without local time: day %s, start %s; want it in the configured zone", activity.Day, activity.StartLocal)
		}
		if activity := byID[1]; activity.DistanceM != 5000 || activity.DurationS != 1500 || activity.TypeKey != "running" || activity.AvgHR != 0 {
			t.Errorf("stored run = %+v", activity)
		}
	})
}

// listGarmin is a fakeGarmin whose activity list is fixed.
type listGarmin struct {
	*fakeGarmin
	list []garminconnect.Activity
}

func (fake listGarmin) Activities(context.Context, time.Time, time.Time) ([]garminconnect.Activity, error) {
	return fake.list, nil
}

func TestSyncFillsParentType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", TypeID: 1, ParentID: 17, Day: day(-3)})
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "trail_running", TypeID: 6, ParentID: 1, Day: day(-2)})
		harness.fake.addActivity(fakeActivity{ID: 3, TypeKey: "indoor_rowing", TypeID: 15, ParentID: 29, Day: day(-1)})
		harness.run(harness.worker)

		got := map[int64]garminsync.Activity{}
		for _, activity := range harness.activities() {
			got[activity.ID] = activity
		}
		if trail := got[2]; trail.TypeID != 6 || trail.ParentTypeID != 1 || trail.ParentTypeKey != "running" {
			t.Errorf("trail run = %+v, want type 6, parent 1 key running", trail)
		}
		if rowing := got[3]; rowing.ParentTypeID != 29 || rowing.ParentTypeKey != "" {
			t.Errorf("rowing = %+v, want parent id 29 and no parent key", rowing)
		}
	})
}

func TestSyncFillsParentKeyWhenParentArrivesLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addActivity(fakeActivity{ID: 2, TypeKey: "trail_running", TypeID: 6, ParentID: 1, Day: day(-2)})
		harness.run(harness.worker)
		harness.fake.addActivity(fakeActivity{ID: 1, TypeKey: "running", TypeID: 1, ParentID: 17, Day: day(-1)})
		harness.syncAgain()

		for _, activity := range harness.activities() {
			if activity.ID == 2 && activity.ParentTypeKey != "running" {
				t.Errorf("trail run parent key = %q, want running", activity.ParentTypeKey)
			}
		}
	})
}

func TestIsRun(t *testing.T) {
	tests := []struct {
		typeKey string
		want    bool
	}{
		{"running", true},
		{"trail_running", true},
		{"treadmill_running", true},
		{"track_running", true},
		{"strength_training", false},
		{"cycling", false},
		{"", false},
	}
	for _, test := range tests {
		if got := garminsync.IsRun(test.typeKey); got != test.want {
			t.Errorf("IsRun(%q) = %v, want %v", test.typeKey, got, test.want)
		}
	}
}
