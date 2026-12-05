package garminsync_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

// throttleOnce makes the first call to method fail with ErrRateLimited.
func throttleOnce(h *harness, method string) {
	throttled := false
	h.g.setHook(func(_ context.Context, c call) error {
		if c.Method == method && !throttled {
			throttled = true
			return fmt.Errorf("garmin: daily summaries: %w", garminconnect.ErrRateLimited)
		}
		return nil
	})
}

func TestThrottleWaitsFiveMinutesThenResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-1))
		throttleOnce(h, mDailies)

		h.run(h.w)

		h.wantState("throttled")
		if got, want := h.w.Status().RetryAt, base.Add(5*time.Minute); !got.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", got, want)
		}
		events := h.events()
		if len(events) != 1 {
			t.Fatalf("events = %+v, want one throttle", events)
		}
		e := events[0]
		// 13 activity chunks, then the throttled daily summaries request.
		if e.Kind != "throttled" || e.Phase != "health" || e.RequestsSoFar != 14 || !e.At.Equal(base) {
			t.Errorf("event = %+v", e)
		}
		if !strings.Contains(h.logs.String(), "level=WARN") {
			t.Errorf("no warning logged: %s", h.logs.String())
		}

		advance(5*time.Minute - time.Second)
		h.wantState("throttled")
		advance(time.Second)

		h.wantState("up_to_date")
		if got := h.w.Status().RetryAt; !got.IsZero() {
			t.Errorf("RetryAt = %v after resuming, want zero", got)
		}
		if got := h.healthCounts()[store.KindDaily]; got != 1 {
			t.Errorf("daily days = %d, want 1", got)
		}
		if n := len(h.g.callsTo(mActivities)); n != 13 {
			t.Errorf("activity requests = %d, want 13 (resumed, not restarted)", n)
		}
	})
}

func TestTriggerDuringThrottleWaitIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		throttleOnce(h, mDailies)
		h.run(h.w)

		h.w.Trigger()
		advance(5 * time.Minute)

		h.wantState("up_to_date")
		if n := len(h.g.callsTo(mActivities)); n != 1 {
			t.Errorf("activity requests = %d, want 1 (no extra sync)", n)
		}
	})
}

func TestShutdownDuringThrottleWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		throttleOnce(h, mActivities)
		stop := h.run(h.w)
		h.wantState("throttled")

		returned := make(chan struct{})
		go func() {
			stop()
			close(returned)
		}()
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatal("Run did not return while waiting out a throttle")
		}
	})
}

func TestKeyRejectedStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.setHook(func(context.Context, call) error {
			return fmt.Errorf("garmin: obtaining access token: %w", auth.ErrInvalidKey)
		})

		h.run(h.w)
		h.wantState("key_rejected")
		h.w.Trigger()
		h.w.Refresh()
		advance(time.Hour)

		if n := h.g.totalCalls(); n != 1 {
			t.Errorf("Garmin calls = %d, want 1", n)
		}
		h.wantState("key_rejected")
		if len(h.events()) != 0 {
			t.Errorf("a rejected key was logged as an item failure: %+v", h.events())
		}
	})
}

func TestUnavailableIsACopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mSleep || c.Method == mDailies {
				return garminconnect.ErrForbidden
			}
			return nil
		})
		h.run(h.w)

		got := h.w.Status().Unavailable
		if !slices.Equal(got, []string{store.KindDaily, store.KindSleep}) {
			t.Fatalf("Unavailable = %v, want [daily sleep]", got)
		}
		got[0] = "changed"
		if again := h.w.Status().Unavailable; again[0] != store.KindDaily {
			t.Errorf("Status shares its Unavailable slice: %v", again)
		}
	})
}

func TestRefreshRetriesSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(h, &failing)
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Fatalf("SkippedItems = %d, want 1", n)
		}

		failing = false
		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if n := len(h.g.callsTo(mSeries)); n != 4 {
			t.Errorf("series requests = %d, want 4", n)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
	})
}

func TestTriggerWhileBusyIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		release := make(chan struct{})
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mActivities && len(h.g.callsTo(mActivities)) == 1 {
				<-release
			}
			return nil
		})

		h.run(h.w)
		h.wantState("syncing")
		h.w.Trigger()
		h.w.Trigger()
		close(release)
		synctest.Wait()

		if n := len(h.g.callsTo(mActivities)); n != 2 {
			t.Errorf("syncs = %d, want 2 (the first and one extra)", n)
		}
	})
}

func TestTriggerIfStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.run(h.w)

		advance(15*time.Minute - time.Second)
		h.w.TriggerIfStale()
		synctest.Wait()
		if n := len(h.g.callsTo(mActivities)); n != 1 {
			t.Errorf("syncs within 15 minutes = %d, want 1", n)
		}

		advance(time.Second)
		h.w.TriggerIfStale()
		synctest.Wait()
		if n := len(h.g.callsTo(mActivities)); n != 2 {
			t.Errorf("syncs after 15 minutes = %d, want 2", n)
		}
	})
}

func TestFetchAnotherYearIgnoredWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: monthsAgo(30)})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: monthsAgo(18)})
		h.run(h.w)
		// The extension stops at a failing chunk of the added year.
		failChunk(h, mActivities, day(-731))
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()
		h.g.setHook(nil)

		// Pressed again while the first extension is unfinished: ignored.
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}

		// The next sync finishes the extension.
		h.syncAgain()
		if got := h.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored = %v, want [2]", got)
		}
		h.wantState("up_to_date")

		// Once the extension is done, another year can be fetched.
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()
		if got := h.progress().BackfillFrom; got != monthsAgo(36) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(36))
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored = %v, want [1 2]", got)
		}
	})
}

func TestFetchAnotherYearTwiceInQuickSuccession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.run(h.w)
		advance(time.Hour)

		h.w.FetchAnotherYear()
		h.w.FetchAnotherYear()
		synctest.Wait()

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (one year)", got, monthsAgo(24))
		}
	})
}

func TestFetchAnotherYearIgnoredAfterRestartWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		p := syncedProgress(time.Hour)
		p.BackfillFrom = monthsAgo(24)
		p.ActivitiesExtendTo, p.ActivitiesResumeAt = day(-366), day(0)
		h.setProgress(p)
		h.w.FetchAnotherYear() // queued before Run starts

		h.run(h.w)

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}
		h.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeBackfillDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(store.Progress{BackfillFrom: monthsAgo(12)})
		// Ignored: extending a backfill not yet done could add a second year
		// on a repeated press, with no saved extension to tell.
		h.w.FetchAnotherYear()

		h.run(h.w)

		if got := h.progress().BackfillFrom; got != monthsAgo(12) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(12))
		}
		h.wantState("up_to_date")
	})
}

func TestFetchAnotherYearIgnoredBeforeFirstCompleteSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		// Chunks done, but no complete sync yet (say a phase was blocked).
		h.setProgress(store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: day(0)})
		h.w.FetchAnotherYear()

		h.run(h.w)

		if got := h.progress().BackfillFrom; got != monthsAgo(12) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(12))
		}
	})
}

func TestRefusedKindsShownAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addHealthDays(day(-20))
		if err := h.st.SetRefusedFrom(t.Context(), store.KindHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mHRV {
				<-release
				return garminconnect.ErrForbidden
			}
			return nil
		})

		h.run(h.w)
		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable during the first sync = %v, want [hrv]", got)
		}
		close(release)
		synctest.Wait()

		// Asked once per restart: one request, then none until Refresh.
		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests in the first sync = %d, want 1", n)
		}
		h.syncAgain()
		if n := len(h.g.callsTo(mHRV)); n != 1 {
			t.Errorf("HRV requests after the next sync = %d, want still 1", n)
		}
		if got := h.w.Status().Unavailable; !slices.Equal(got, []string{store.KindHRV}) {
			t.Errorf("Unavailable = %v, want [hrv]", got)
		}
	})
}

func TestRefusedKindsUnreadableAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		if err := h.st.Close(); err != nil {
			t.Fatal(err)
		}
		h.run(h.w)
		if !strings.Contains(h.logs.String(), "refused") {
			t.Errorf("failure to read refused kinds not logged: %s", h.logs.String())
		}
	})
}

func TestFailedExtensionIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		good := syncedProgress(time.Hour)
		h.setProgress(good)
		h.w.FetchAnotherYear() // accepted; applied when the sync starts
		bad := good
		bad.BackfillFrom = "bad"
		h.setProgress(bad)

		h.run(h.w)
		h.wantState("idle")

		h.setProgress(good)
		h.syncAgain()

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (the extension retried)", got, monthsAgo(24))
		}
	})
}

// onLog is a log writer that calls f with each line, as the worker logs it.
type onLog func(line string)

func (f onLog) Write(p []byte) (int, error) {
	f(string(p))
	return len(p), nil
}

func TestFailedStartRetriedOnceWithoutPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		good := syncedProgress(time.Hour)
		h.setProgress(good)
		// HRV was refused before the restart: the first sync asks again.
		if err := h.st.SetRefusedFrom(t.Context(), store.KindHRV, day(-30)); err != nil {
			t.Fatal(err)
		}
		bad := good
		bad.BackfillFrom = "bad"
		stops := 0
		// The store recovers as soon as the failed start is logged.
		recoverStore := onLog(func(line string) {
			if strings.Contains(line, "garmin sync: stopped") {
				stops++
				h.setProgress(good)
			}
		})
		w := garminsync.New(h.st, h.g, h.counter, time.UTC, slog.New(slog.NewTextHandler(recoverStore, nil)), h.now)
		w.FetchAnotherYear()
		h.setProgress(bad)

		h.run(w)

		if stops != 1 {
			t.Errorf("failed starts = %d, want 1", stops)
		}
		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s (the extension retried without a press)", got, monthsAgo(24))
		}
		if len(h.g.callsTo(mHRV)) == 0 {
			t.Error("HRV not asked again after the failed start")
		}
	})
}

func TestFailedStartDoesNotSpin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.w.FetchAnotherYear()
		bad := syncedProgress(time.Hour)
		bad.BackfillFrom = "bad"
		h.setProgress(bad)

		h.run(h.w)
		advance(time.Hour)

		stops := func() int { return strings.Count(h.logs.String(), "garmin sync: stopped") }
		if n := stops(); n != 2 {
			t.Errorf("failed starts = %d, want 2 (the sync and one retry)", n)
		}
		h.wantState("idle")

		h.w.TriggerIfStale()
		synctest.Wait()
		advance(time.Hour)
		if n := stops(); n != 4 {
			t.Errorf("failed starts after a stale trigger = %d, want 4 (one more retry)", n)
		}
	})
}

func TestNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		w := garminsync.New(h.st, nil, h.counter, time.UTC, slog.New(slog.DiscardHandler), h.now)
		if got := w.Status().State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}

		stop := h.run(w)
		w.Trigger()
		w.TriggerIfStale()
		w.FetchAnotherYear()
		w.Refresh()
		synctest.Wait()
		if got := w.Status().State; got != "not_connected" {
			t.Errorf("State = %q, want not_connected", got)
		}
		if p := h.progress(); p != (store.Progress{}) {
			t.Errorf("progress = %+v, want none", p)
		}
		stop()
	})
}

func TestStoreFailureEndsSync(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(h *harness)
		method string // the store is closed as this Garmin request starts
		err    error  // what that request returns
	}{
		{"recording a failure", nil, mActivities, garminconnect.ErrServer},
		{"logging a throttle", nil, mActivities, garminconnect.ErrRateLimited},
		{"storing an activity", func(h *harness) {
			h.setProgress(syncedProgress(time.Hour)) // one chunk, holding the activity
			h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-1)})
		}, mActivities, nil},
		{"deleting missing activities", nil, mActivities, nil},
		{"storing a health day", func(h *harness) {
			h.setProgress(syncedProgress(time.Hour)) // one chunk, holding the day
			h.g.addHealthDays(day(-1))
		}, mDailies, nil},
		{"clearing a health failure", nil, mDailies, nil},
		{"saving progress", nil, mVO2Max, garminconnect.ErrForbidden},
		{"storing splits", func(h *harness) {
			h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		}, mSeries, nil},
		{"storing a refused kind's history", func(h *harness) {
			h.setProgress(syncedProgress(time.Hour))
			h.g.addHealthDays(day(-20))
			if err := h.st.SetRefusedFrom(h.t.Context(), store.KindHRV, day(-30)); err != nil {
				h.t.Fatal(err)
			}
		}, mHRV, nil},
		{"forgetting a refused kind's failures", nil, mHRV, garminconnect.ErrForbidden},
		{"marking no splits", func(h *harness) {
			h.g.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})
		}, mSeries, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				if tc.setup != nil {
					tc.setup(h)
				}
				closed := false
				h.g.setHook(func(_ context.Context, c call) error {
					if c.Method != tc.method || closed {
						return nil
					}
					closed = true
					// Closing the store makes the worker's next write fail.
					return errors.Join(tc.err, h.st.Close())
				})

				h.run(h.w)

				h.wantState("idle")
				if !strings.Contains(h.logs.String(), "level=ERROR") {
					t.Errorf("store failure not logged as an error: %s", h.logs.String())
				}
			})
		})
	}
}

func TestStoreUnreadableAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		if err := h.st.Close(); err != nil {
			t.Fatal(err)
		}

		h.run(h.w)
		h.wantState("idle")
		if n := h.g.totalCalls(); n != 0 {
			t.Errorf("Garmin requests = %d, want 0", n)
		}

		h.w.FetchAnotherYear() // can't read the progress: ignored
		synctest.Wait()
		if !strings.Contains(h.logs.String(), "read progress") {
			t.Errorf("FetchAnotherYear failure not logged: %s", h.logs.String())
		}

		// Refresh can't reset the skipped items either, so it doesn't sync.
		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()
		if n := h.g.totalCalls(); n != 0 {
			t.Errorf("Garmin requests after Refresh = %d, want 0", n)
		}
		if !strings.Contains(h.logs.String(), "reset skipped items") {
			t.Errorf("Refresh failure not logged: %s", h.logs.String())
		}
	})
}
