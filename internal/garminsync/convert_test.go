package garminsync_test

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestActivityDayFromLocalStartTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		list := decodeActivities(t, `{"activityId":1,"activityType":{"typeKey":"running"},
			"startTimeLocal":"2026-12-03 23:30:00","startTimeGMT":"2026-12-03 21:30:00","distance":5000,"duration":1500}`,
			`{"activityId":2,"activityType":{"typeKey":"strength_training"},
			"startTimeGMT":"2026-12-03 23:30:00","duration":1500}`)
		zone := time.FixedZone("UTC+2", 2*60*60)
		w := garminsync.New(h.st, listGarmin{h.g, list}, h.counter, zone,
			slog.New(slog.DiscardHandler), h.now)

		h.run(w)

		acts, err := h.st.LatestActivities(t.Context(), 10)
		if err != nil || len(acts) != 2 {
			t.Fatalf("LatestActivities = %+v, %v", acts, err)
		}
		byID := map[int64]store.Activity{acts[0].ID: acts[0], acts[1].ID: acts[1]}
		if a := byID[1]; a.Day != "2026-12-03" || a.StartLocal.Format(time.RFC3339) != "2026-12-03T23:30:00+02:00" {
			t.Errorf("late run day %s, start %s; want Garmin's local 2026-12-03 23:30+02:00", a.Day, a.StartLocal)
		}
		if a := byID[2]; a.Day != "2026-12-04" || a.StartLocal.Format(time.RFC3339) != "2026-12-04T01:30:00+02:00" {
			t.Errorf("activity without local time: day %s, start %s; want it in the configured zone", a.Day, a.StartLocal)
		}
		if a := byID[1]; a.DistanceM != 5000 || a.DurationS != 1500 || a.TypeKey != "running" || a.AvgHR != 0 {
			t.Errorf("stored run = %+v", a)
		}
	})
}

// listGarmin is a fakeGarmin whose activity list is fixed.
type listGarmin struct {
	*fakeGarmin
	list []garminconnect.Activity
}

func (l listGarmin) Activities(context.Context, time.Time, time.Time) ([]garminconnect.Activity, error) {
	return l.list, nil
}
