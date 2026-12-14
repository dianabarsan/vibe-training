package garminsync_test

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

// wantWindow checks that every range request of the last sync covered from
// to to.
func wantWindow(t *testing.T, fake *fakeGarmin, from, to string) {
	t.Helper()
	for _, method := range []string{mActivities, mDailies, mSleep, mHRV, mVO2Max} {
		calls := fake.callsTo(method)
		if len(calls) != 1 || calls[0].From != from || calls[0].To != to {
			t.Errorf("%s requests = %+v, want one from %s to %s", method, calls, from, to)
		}
	}
}

func TestSyncWindowMinimumTwoDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.run(harness.worker)
		harness.fake.resetCalls()

		advance(time.Hour)
		harness.worker.Sync(garminsync.TriggerTimer)
		synctest.Wait()

		// Two days back from today, plus one extra day at each end.
		wantWindow(t, harness.fake, day(-3), day(1))
		if got, want := harness.progress().LastSyncAt, base.Add(time.Hour); !got.Equal(want) {
			t.Errorf("LastSyncAt = %v, want %v", got, want)
		}
	})
}

func TestSyncWindowCoversGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		progress := syncedProgress(9 * 24 * time.Hour)
		progress.ActivitiesDoneTo, progress.HealthDoneTo = day(-9), day(-9)
		harness.setProgress(progress)

		harness.run(harness.worker)

		wantWindow(t, harness.fake, day(-10), day(1))
		if got := harness.worker.Status(t.Context()).LastSyncAt; !got.Equal(base) {
			t.Errorf("LastSyncAt = %v, want %v", got, base)
		}
	})
}

func TestSyncWindowUsesConfiguredZone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		// 10:00 UTC on 4 December is already 5 December in Kiritimati (UTC+14).
		zone := time.FixedZone("UTC+14", 14*60*60)
		worker := garminsync.New(harness.database, harness.fake, harness.counter, zone, slog.New(slog.DiscardHandler), harness.now)

		harness.run(worker)

		wantWindow(t, harness.fake, day(-2), day(2))
	})
}

func TestRequestsSpanAtMostThirtyOneDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)

		harness.run(harness.worker)
		harness.worker.FetchAnotherYear()
		synctest.Wait()

		// The library splits a sleep request longer than 31 days in two.
		for _, method := range rangeMethods {
			for _, call := range harness.fake.callsTo(method) {
				from, _ := time.Parse(time.DateOnly, call.From)
				to, _ := time.Parse(time.DateOnly, call.To)
				if days := int(to.Sub(from).Hours()/24) + 1; days > 31 {
					t.Errorf("%s request %s to %s covers %d days, want at most 31", method, call.From, call.To, days)
				}
			}
		}
	})
}

func TestTodayInConfiguredZone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		advance(13*time.Hour + 30*time.Minute) // 23:30 UTC, already 5 December in Bucharest
		progress := syncedProgress(0)
		progress.LastSyncAt = harness.now().Add(-time.Hour) // 00:30 on 5 December in Bucharest
		harness.setProgress(progress)
		zone, err := time.LoadLocation("Europe/Bucharest")
		if err != nil {
			t.Fatal(err)
		}
		worker := garminsync.New(harness.database, harness.fake, harness.counter, zone, slog.New(slog.DiscardHandler), harness.now)

		harness.run(worker)

		// Today is 5 December: the window is 3 to 5 December, plus a day each end.
		wantWindow(t, harness.fake, day(-2), day(2))
	})
}

func TestSyncWindowStartsFromLastSyncStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.setProgress(syncedProgress(time.Hour))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, call call) error {
			if call.Method == mVO2Max {
				<-release // held while the clock moves on
			}
			return nil
		})
		harness.run(harness.worker)
		advance(72 * time.Hour) // a sync that takes three days
		harness.fake.setHook(nil)
		close(release)
		synctest.Wait()
		if got := harness.progress().LastSyncAt; !got.Equal(base) {
			t.Errorf("LastSyncAt = %v, want the sync's start %v", got, base)
		}
		end := base.Add(72 * time.Hour)
		if got := harness.progress().LastSyncEnd; !got.Equal(end) {
			t.Errorf("LastSyncEnd = %v, want the sync's end %v", got, end)
		}
		if got := harness.worker.Status(t.Context()).LastSyncAt; !got.Equal(end) {
			t.Errorf("Status(ctx).LastSyncAt = %v, want the sync's end %v", got, end)
		}
		harness.fake.resetCalls()

		harness.syncAgain()

		// Today is 7 December; the last sync fetched up to 4 December.
		wantWindow(t, harness.fake, day(-1), day(4))
	})
}
