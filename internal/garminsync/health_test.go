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
		h := newHarness(t)
		h.g.addHealthDays(day(-40), day(-1))
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mHRV {
				return fmt.Errorf("garmin: hrv: %w", garminconnect.ErrForbidden)
			}
			return nil
		})

		h.run(h.w)

		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{store.KindDaily: 2, store.KindSleep: 2, store.KindVO2Max: 2}
		if got := h.healthCounts(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("health counts = %v, want %v", got, want)
		}
		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests = %d, want 1 (skipped after the 403)", n)
		}
		h.wantState("up_to_date")
	})
}

func TestVO2MaxDayFromAnyEstimate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		body := `[{"cycling":{"calendarDate":"` + day(-1) + `","vo2MaxValue":48}},{}]`
		list, err := viaLibrary(body).VO2Max(t.Context(), base, base)
		if err != nil {
			t.Fatal(err)
		}
		w := garminsync.New(h.st, vo2Garmin{h.g, list}, h.counter, time.UTC, slog.New(slog.DiscardHandler), h.now)

		h.run(w)

		if got := h.healthCounts()[store.KindVO2Max]; got != 1 {
			t.Errorf("VO2 max days = %d, want 1 (the cycling estimate; the undated entry dropped)", got)
		}
	})
}

// vo2Garmin is a fakeGarmin whose VO2 max list is fixed.
type vo2Garmin struct {
	*fakeGarmin
	list []garminconnect.VO2MaxDay
}

func (v vo2Garmin) VO2Max(context.Context, time.Time, time.Time) ([]garminconnect.VO2MaxDay, error) {
	return v.list, nil
}
