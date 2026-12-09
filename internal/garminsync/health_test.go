package garminsync_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestForbiddenHealthKindMarkedUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-40), day(-1))
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mHRV {
				return fmt.Errorf("garmin: hrv: %w", garminconnect.ErrForbidden)
			}
			return nil
		})

		harness.run(harness.worker)

		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{store.KindDaily: 2, store.KindSleep: 2, store.KindVO2Max: 2}
		if got := harness.healthCounts(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("health counts = %v, want %v", got, want)
		}
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests = %d, want 1 (skipped after the 403)", count)
		}
		harness.wantState("up_to_date")
	})
}

func TestVO2MaxDayFromAnyEstimate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		body := `[{"cycling":{"calendarDate":"` + day(-1) + `","vo2MaxValue":48}},{}]`
		list, err := viaLibrary(body).VO2Max(t.Context(), base, base)
		if err != nil {
			t.Fatal(err)
		}
		worker := garminsync.New(harness.db, vo2Garmin{harness.fake, list}, harness.counter, time.UTC, slog.New(slog.DiscardHandler), harness.now)

		harness.run(worker)

		if got := harness.healthCounts()[store.KindVO2Max]; got != 1 {
			t.Errorf("VO2 max days = %d, want 1 (the cycling estimate; the undated entry dropped)", got)
		}
	})
}

// vo2Garmin is a fakeGarmin whose VO2 max list is fixed.
type vo2Garmin struct {
	*fakeGarmin
	list []garminconnect.VO2MaxDay
}

func (value vo2Garmin) VO2Max(context.Context, time.Time, time.Time) ([]garminconnect.VO2MaxDay, error) {
	return value.list, nil
}
