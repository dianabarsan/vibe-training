package garminsync_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestForbiddenHealthTypeMarkedUnavailable(t *testing.T) {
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

		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{garminsync.TypeHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{garminsync.TypeDaily: 2, garminsync.TypeSleep: 2, garminsync.TypeVO2Max: 2}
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
		worker := garminsync.New(harness.database, vo2Garmin{harness.fake, list}, time.UTC, slog.New(slog.DiscardHandler), harness.now)

		harness.run(worker)

		if got := harness.healthCounts()[garminsync.TypeVO2Max]; got != 1 {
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

func TestFetchDaysSkipsEntriesWithoutDate(t *testing.T) {
	body := `[{"cycling":{"calendarDate":"2026-12-01","vo2MaxValue":48}},{}]`
	list, err := viaLibrary(body).VO2Max(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}

	days, err := garminsync.FetchDays(t.Context(), vo2Garmin{newFakeGarmin(t), list}, garminsync.TypeVO2Max, base, base)
	if err != nil {
		t.Fatalf("FetchDays: %v", err)
	}
	if len(days) != 1 || days[0].Day != "2026-12-01" {
		t.Errorf("days = %+v, want only 2026-12-01", days)
	}
}

func TestFetchDaysReturnsGarminError(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.setHook(func(context.Context, call) error { return fmt.Errorf("garmin: sleep: %w", garminconnect.ErrForbidden) })

	days, err := garminsync.FetchDays(t.Context(), fake, garminsync.TypeSleep, base, base)

	if !errors.Is(err, garminconnect.ErrForbidden) || days != nil {
		t.Errorf("FetchDays = %v, %v; want nil and Garmin's ErrForbidden", days, err)
	}
}
