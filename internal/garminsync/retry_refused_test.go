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

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// forbidHRV makes every HRV request fail with a 403 while *refused is true.
func forbidHRV(harness *harness, refused *bool) {
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == mHRV && *refused {
			return fmt.Errorf("garmin: hrv: %w", garminconnect.ErrForbidden)
		}
		return nil
	})
}

// refusedHRVDays are the health days of the refused-HRV tests.
var refusedHRVDays = []string{day(-360), day(-200), day(-40), day(-1)}

// syncWithHRVRefused stores refusedHRVDays and runs the first sync with HRV
// refused.
func syncWithHRVRefused(harness *harness) {
	harness.fake.addHealthDays(refusedHRVDays...)
	refused := true
	forbidHRV(harness, &refused)
	harness.run(harness.worker)
}

// restartWithHRVAllowed restarts the worker an hour on, with HRV provided again.
func restartWithHRVAllowed(harness *harness) {
	harness.fake.setHook(nil)
	harness.fake.resetCalls()
	advance(time.Hour)
	harness.worker = harness.newWorker()
	harness.run(harness.worker)
}

func TestRefusedHealthTypeSkippedForRestOfSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		syncWithHRVRefused(harness)

		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests = %d, want 1 (none after the 403)", count)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{health.TypeHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
		want := map[string]int{health.TypeDaily: 4, health.TypeSleep: 4, health.TypeVO2Max: 4}
		if got := harness.healthCounts(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("health counts = %v, want %v", got, want)
		}
		harness.wantState("up_to_date")
	})
}

func TestRefusedHealthTypeHistoryFetchedAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		syncWithHRVRefused(harness)
		restartWithHRVAllowed(harness)

		if got := harness.healthCounts()[health.TypeHRV]; got != len(refusedHRVDays) {
			t.Errorf("HRV days after restart = %d, want %d", got, len(refusedHRVDays))
		}
		hrv := harness.fake.callsTo(mHRV)
		if len(hrv) == 0 || hrv[0].From != day(-366) {
			t.Errorf("HRV requests = %+v, want the history from %s", hrv, day(-366))
		}
		if count := len(harness.fake.callsTo(mSleep)); count != 1 {
			t.Errorf("sleep requests = %d, want only the window", count)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}
	})
}

func TestRefusedHealthTypeCaughtUpFetchesWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		syncWithHRVRefused(harness)
		restartWithHRVAllowed(harness)

		// Caught up: the next sync fetches only its window.
		harness.fake.resetCalls()
		harness.syncAgain()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests on the next sync = %d, want 1", count)
		}
	})
}

func TestRefusedHealthTypeRetriedAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// Still refused: one request, still unavailable, nothing lost.
		harness.fake.resetCalls()
		harness.restartLater()
		if count := len(harness.fake.callsTo(mHRV)); count != 1 {
			t.Errorf("HRV requests while refused = %d, want 1", count)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{health.TypeHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}

		refused = false
		harness.restartLater()
		if got := harness.healthCounts()[health.TypeHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; len(got) != 0 {
			t.Errorf("Unavailable = %v, want none", got)
		}
	})
}

func TestRefusedHealthTypeDuringCatchUp(t *testing.T) {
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
		if got := harness.healthCounts()[health.TypeHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2", got)
		}
	})
}

func TestRefusedHealthTypeForgetsItsFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-350), day(-1))
		failChunk(harness, mHRV, day(-366))
		harness.run(harness.worker)
		harness.syncAgain()
		harness.syncAgain()
		if count := harness.worker.Status(t.Context()).SkippedItems; count != 1 {
			t.Fatalf("GetSkippedItemCount = %d, want 1", count)
		}

		refused := true
		forbidHRV(harness, &refused)
		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerRefresh) // the window's HRV is refused
		synctest.Wait()
		if count := harness.worker.Status(t.Context()).SkippedItems; count != 0 {
			t.Errorf("GetSkippedItemCount after the 403 = %d, want 0 (the refused type's history is kept for later)", count)
		}

		refused = false
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		if got := harness.healthCounts()[health.TypeHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (including the once-skipped chunk)", got)
		}
	})
}

func TestRefusedHealthTypeNotRequestedUntilRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)
		harness.fake.resetCalls()

		harness.syncAgain()

		if count := len(harness.fake.callsTo(mHRV)); count != 0 {
			t.Errorf("HRV requests = %d, want 0 until a restart", count)
		}
		if got := harness.worker.Status(t.Context()).Unavailable; !slices.Equal(got, []string{health.TypeHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

// failHistoryRefuseWindow fails the first chunk of HRV history, refuses the
// window's HRV, and throttles sleep once, so the pass reruns.
func failHistoryRefuseWindow(harness *harness) {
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
}

func TestRefusedAgainAfterFailedCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(day(-200), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		failHistoryRefuseWindow(harness)
		harness.fake.resetCalls()
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		advance(5 * time.Minute)

		if count := len(harness.fake.callsTo(mHRV)); count != 2 {
			t.Errorf("HRV requests = %d, want 2 (history once, window once)", count)
		}
		harness.wantSkipped(0)
		harness.wantState("up_to_date")

		harness.fake.setHook(nil)
		harness.worker = harness.newWorker()
		advance(time.Hour)
		harness.run(harness.worker)
		if got := harness.healthCounts()[health.TypeHRV]; got != 2 {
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
				if err := garminsync.SetRefusedFrom(t.Context(), harness.database, health.TypeHRV, test.from); err != nil {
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

func TestRefusedHealthTypeCoversAddedYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.fake.addHealthDays(monthsAgo(18), day(-1))
		refused := true
		forbidHRV(harness, &refused)
		harness.run(harness.worker)

		// Still refused while the added year is fetched.
		harness.fetchAnotherYearLater()
		if got := harness.healthCounts()[health.TypeSleep]; got != 2 {
			t.Fatalf("sleep days = %d, want 2", got)
		}

		refused = false
		harness.restartLater()

		if got := harness.healthCounts()[health.TypeHRV]; got != 2 {
			t.Errorf("HRV days = %d, want 2 (the added year's too)", got)
		}
	})
}
