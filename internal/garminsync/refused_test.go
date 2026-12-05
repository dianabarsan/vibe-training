package garminsync_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// forbidHRV makes every HRV request fail with a 403 while on is true.
func forbidHRV(h *harness, on *bool) {
	h.g.setHook(func(_ context.Context, c call) error {
		if c.Method == mHRV && *on {
			return fmt.Errorf("garmin: hrv: %w", garminconnect.ErrForbidden)
		}
		return nil
	})
}

func TestRefusedKindHistoryFetchedAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		days := []string{day(-360), day(-200), day(-40), day(-1)}
		h.g.addHealthDays(days...)
		refused := true
		forbidHRV(h, &refused)

		h.run(h.w)

		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests = %d, want 1 (none after the 403)", n)
		}
		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{store.KindDaily: 4, store.KindSleep: 4, store.KindVO2Max: 4}
		if got := h.healthCounts(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("health counts = %v, want %v", got, want)
		}
		h.wantState("up_to_date")

		refused = false
		h.g.resetCalls()
		advance(time.Hour)
		h.w = h.newWorker()
		h.run(h.w)

		if got := h.healthCounts()[store.KindHRV]; got != len(days) {
			t.Errorf("HRV days after restart = %d, want %d", got, len(days))
		}
		hrv := h.g.callsTo(mHRV)
		if len(hrv) == 0 || hrv[0].From != day(-366) {
			t.Errorf("HRV requests = %+v, want the history from %s", hrv, day(-366))
		}
		if n := len(h.g.callsTo(mSleep)); n != 1 {
			t.Errorf("sleep requests = %d, want only the window", n)
		}
		if got := h.w.Status().Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}

		// Caught up: the next sync fetches only its window.
		h.g.resetCalls()
		h.syncAgain()
		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests on the next sync = %d, want 1", n)
		}
	})
}

func TestRefusedKindRetriedByRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(h, &refused)
		h.run(h.w)

		// Still refused: one request, still unavailable, nothing lost.
		h.g.resetCalls()
		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()
		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests while refused = %d, want 1", n)
		}
		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}

		refused = false
		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()
		if got := h.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
		if got := h.w.Status().Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}
	})
}

func TestRefusedKindDuringCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(h, &refused)
		h.run(h.w)

		// Allowed for the first catch-up chunk only.
		refused = false
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mHRV && len(h.g.callsTo(mHRV)) > 2 {
				return garminconnect.ErrForbidden
			}
			return nil
		})
		h.w = h.newWorker()
		advance(time.Hour)
		h.run(h.w)
		h.g.setHook(nil)
		h.g.resetCalls()

		h.w = h.newWorker()
		advance(time.Hour)
		h.run(h.w)

		if got := h.g.callsTo(mHRV); len(got) == 0 || got[0].From != day(-337) {
			t.Errorf("HRV requests = %+v, want the history from the second chunk (%s)", got, day(-337))
		}
		if got := h.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
	})
}

func TestRefusedKindForgetsItsFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-350), day(-1))
		failChunk(h, mHRV, day(-366))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Fatalf("SkippedItems = %d, want 1", n)
		}

		refused := true
		forbidHRV(h, &refused)
		advance(time.Hour)
		h.w.Refresh() // retries the skipped chunk, which is now refused
		synctest.Wait()
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems after the 403 = %d, want 0 (the refused kind's history is kept for later)", n)
		}

		refused = false
		h.w = h.newWorker()
		advance(time.Hour)
		h.run(h.w)
		if got := h.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (including the once-skipped chunk)", got)
		}
	})
}

func TestRefusedKindNotRequestedUntilRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-1))
		refused := true
		forbidHRV(h, &refused)
		h.run(h.w)
		h.g.resetCalls()

		h.syncAgain()

		if n := len(h.g.callsTo(mHRV)); n != 0 {
			t.Errorf("HRV requests = %d, want 0 until Refresh or a restart", n)
		}
		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

func TestRefusedAgainAfterFailedCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(h, &refused)
		h.run(h.w)

		// After a restart the history's first chunk fails, the window's HRV
		// is refused, and sleep is throttled once, so the pass reruns.
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			switch {
			case c.Method == mHRV && c.From == day(-366):
				return garminconnect.ErrServer
			case c.Method == mHRV:
				return garminconnect.ErrForbidden
			case c.Method == mSleep && !throttled:
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		h.g.resetCalls()
		h.w = h.newWorker()
		advance(time.Hour)
		h.run(h.w)
		advance(5 * time.Minute)

		if n := len(h.g.callsTo(mHRV)); n != 2 {
			t.Errorf("HRV requests = %d, want 2 (history once, window once)", n)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
		h.wantState("up_to_date")

		h.g.setHook(nil)
		h.w = h.newWorker()
		advance(time.Hour)
		h.run(h.w)
		if got := h.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (the history kept from its first chunk)", got)
		}
	})
}

func TestCorruptRefusedDayEndsSync(t *testing.T) {
	tests := []struct {
		name     string
		from     string
		healthTo string
	}{
		{"refused from", "bad", day(0)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				p := syncedProgress(time.Hour)
				p.HealthDoneTo = tc.healthTo
				h.setProgress(p)
				if err := h.st.SetRefusedFrom(t.Context(), store.KindHRV, tc.from); err != nil {
					t.Fatal(err)
				}

				h.run(h.w)

				h.wantState("idle")
				if !strings.Contains(h.logs.String(), "level=ERROR") {
					t.Errorf("corrupt day not logged as an error: %s", h.logs.String())
				}
			})
		})
	}
}

func TestRefusedKindCoversAddedYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(monthsAgo(18), day(-1))
		refused := true
		forbidHRV(h, &refused)
		h.run(h.w)

		// Still refused while the added year is fetched.
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()
		if got := h.healthCounts()[store.KindSleep]; got != 2 {
			t.Fatalf("sleep days = %d, want 2", got)
		}

		refused = false
		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if got := h.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (the added year's too)", got)
		}
	})
}
