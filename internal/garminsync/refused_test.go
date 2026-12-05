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
func forbidHRV(harness *harness, refused *bool) {
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == mHRV && *refused {
			return fmt.Errorf("garmin: hrv: %w", garminconnect.ErrForbidden)
		}
		return nil
	})
}

func TestRefusedKindHistoryFetchedAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		days := []string{day(-360), day(-200), day(-40), day(-1)}
		harness.fake.addHealthDays(days...)
		refused := true
		forbidHRV(harness, &refused)

		harness.run(harness.worker)

		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests = %d, want 1 (none after the 403)", count)
		}
		if got := harness.worker.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{store.KindDaily: 4, store.KindSleep: 4, store.KindVO2Max: 4}
		if got := harness.healthCounts(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("health counts = %v, want %v", got, want)
		}
		harness.wantState("up_to_date")

		refused = false
		harness.fake.resetCalls()
		advance(time.Hour)
		harness.worker = harness.newWorker()
		harness.run(harness.worker)

		if got := harness.healthCounts()[store.KindHRV]; got != len(days) {
			t.Errorf("HRV days after restart = %d, want %d", got, len(days))
		}
		hrv := harness.fake.callsTo(mHRV)
		if len(hrv) == 0 || hrv[0].From != day(-366) {
			t.Errorf("HRV requests = %+v, want the history from %s", hrv, day(-366))
		}
		if count := len(harness.fake.callsTo(mSleep)); count != 1 {
			t.Errorf("sleep requests = %d, want only the window", count)
		}
		if got := harness.worker.Status().Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}

		// Caught up: the next sync fetches only its window.
		harness.fake.resetCalls()
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests on the next sync = %d, want 1", count)
		}
	})
}

func TestRefusedKindRetriedByRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// Still refused: one request, still unavailable, nothing lost.
		harness.fake.resetCalls()
		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests while refused = %d, want 1", count)
		}
		if got := harness.worker.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}

		refused = false
		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()
		if got := harness.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
		if got := harness.worker.Status().Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}
	})
}

func TestRefusedKindDuringCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// Allowed for the first catch-up chunk only.
		refused = false
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mHRV && len(harness.fake.callsTo(mHRV)) > 2 {
				return garminconnect.ErrForbidden
			}
			return nil
		})
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		harness.fake.setHook(nil)
		harness.fake.resetCalls()

		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)

		if got := harness.fake.callsTo(mHRV); len(got) == 0 || got[0].From != day(-337) {
			t.Errorf("HRV requests = %+v, want the history from the second chunk (%s)", got, day(-337))
		}
		if got := harness.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
	})
}

func TestRefusedKindForgetsItsFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-350), day(-1))
		failChunk(harness, mHRV, day(-366))
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		if count := harness.worker.Status().SkippedItems; count != 1 {
			t.Fatalf("SkippedItems = %d, want 1", count)
		}

		refused := true
		forbidHRV(harness, &refused)
		advance(time.Hour)
		harness.worker.Refresh() // retries the skipped chunk, which is now refused
		synctest.Wait()
		if count := harness.worker.Status().SkippedItems; count != 0 {
			t.Errorf("SkippedItems after the 403 = %d, want 0 (the refused kind's history is kept for later)", count)
		}

		refused = false
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		if got := harness.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (including the once-skipped chunk)", got)
		}
	})
}

func TestRefusedKindNotRequestedUntilRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)
		harness.fake.resetCalls()

		harness.syncAgain()

		if count := len(harness.fake.callsTo(mHRV)); count != 0 {
			t.Errorf("HRV requests = %d, want 0 until Refresh or a restart", count)
		}
		if got := harness.worker.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

func TestRefusedAgainAfterFailedCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// After a restart the history's first chunk fails, the window's HRV
		// is refused, and sleep is throttled once, so the pass reruns.
		throttled := false
		harness.fake.setHook(func(_ context.Context, call call) error {
			switch {
			case call.Method == mHRV && call.From == day(-366):
				return garminconnect.ErrServer
			case call.Method == mHRV:
				return garminconnect.ErrForbidden
			case call.Method == mSleep && !throttled:
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		harness.fake.resetCalls()
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		advance(5 * time.Minute)

		if count := len(harness.fake.callsTo(mHRV)); count != 2 {
			t.Errorf("HRV requests = %d, want 2 (history once, window once)", count)
		}
		if count := harness.worker.Status().SkippedItems; count != 0 {
			t.Errorf("SkippedItems = %d, want 0", count)
		}
		harness.wantState("up_to_date")

		harness.fake.setHook(nil)
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		if got := harness.healthCounts()[store.KindHRV]; got != 2 {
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
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t)
				progress := syncedProgress(time.Hour)
				progress.HealthDoneTo = test.healthTo
				harness.setProgress(progress)
				if err := harness.db.SetRefusedFrom(t.Context(), store.KindHRV, test.from); err != nil {
					t.Fatal(err)
				}

				harness.run(harness.worker)

				harness.wantState("idle")
				if !strings.Contains(harness.logs.String(), "level=ERROR") {
					t.Errorf("corrupt day not logged as an error: %s", harness.logs.String())
				}
			})
		})
	}
}

func TestRefusedKindCoversAddedYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(monthsAgo(18), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// Still refused while the added year is fetched.
		advance(time.Hour)
		harness.worker.FetchAnotherYear()
		synctest.Wait()
		if got := harness.healthCounts()[store.KindSleep]; got != 2 {
			t.Fatalf("sleep days = %d, want 2", got)
		}

		refused = false
		advance(time.Hour)
		harness.worker.Refresh()
		synctest.Wait()

		if got := harness.healthCounts()[store.KindHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (the added year's too)", got)
		}
	})
}
