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
func wantWindow(t *testing.T, g *fakeGarmin, from, to string) {
	t.Helper()
	for _, m := range []string{mActivities, mDailies, mSleep, mHRV, mVO2Max} {
		calls := g.callsTo(m)
		if len(calls) != 1 || calls[0].From != from || calls[0].To != to {
			t.Errorf("%s requests = %+v, want one from %s to %s", m, calls, from, to)
		}
	}
}

func TestSyncWindowMinimumTwoDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.run(h.w)
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		// Two days back from today, plus one extra day at each end.
		wantWindow(t, h.g, day(-3), day(1))
		if got, want := h.progress().LastSyncAt, base.Add(time.Hour); !got.Equal(want) {
			t.Errorf("LastSyncAt = %v, want %v", got, want)
		}
	})
}

func TestSyncWindowCoversGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		p := syncedProgress(9 * 24 * time.Hour)
		p.ActivitiesDoneTo, p.HealthDoneTo = day(-9), day(-9)
		h.setProgress(p)

		h.run(h.w)

		wantWindow(t, h.g, day(-10), day(1))
		if got := h.w.Status().LastSyncAt; !got.Equal(base) {
			t.Errorf("LastSyncAt = %v, want %v", got, base)
		}
	})
}

func TestSyncWindowUsesConfiguredZone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		// 10:00 UTC on 4 December is already 5 December in Kiritimati (UTC+14).
		zone := time.FixedZone("UTC+14", 14*60*60)
		w := garminsync.New(h.st, h.g, h.counter, zone, slog.New(slog.DiscardHandler), h.now)

		h.run(w)

		wantWindow(t, h.g, day(-2), day(2))
	})
}

func TestRequestsSpanAtMostThirtyOneDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)

		h.run(h.w)
		h.w.FetchAnotherYear()
		synctest.Wait()

		// The library splits a sleep request longer than 31 days in two.
		for _, m := range rangeMethods {
			for _, c := range h.g.callsTo(m) {
				from, _ := time.Parse(time.DateOnly, c.From)
				to, _ := time.Parse(time.DateOnly, c.To)
				if days := int(to.Sub(from).Hours()/24) + 1; days > 31 {
					t.Errorf("%s request %s to %s covers %d days, want at most 31", m, c.From, c.To, days)
				}
			}
		}
	})
}

func TestTodayInConfiguredZone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		advance(13*time.Hour + 30*time.Minute) // 23:30 UTC, already 5 December in Bucharest
		p := syncedProgress(0)
		p.LastSyncAt = h.now().Add(-time.Hour) // 00:30 on 5 December in Bucharest
		h.setProgress(p)
		zone, err := time.LoadLocation("Europe/Bucharest")
		if err != nil {
			t.Fatal(err)
		}
		w := garminsync.New(h.st, h.g, h.counter, zone, slog.New(slog.DiscardHandler), h.now)

		h.run(w)

		// Today is 5 December: the window is 3 to 5 December, plus a day each end.
		wantWindow(t, h.g, day(-2), day(2))
	})
}

func TestSyncWindowStartsFromLastSyncStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		release := make(chan struct{})
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mVO2Max {
				<-release // held while the clock moves on
			}
			return nil
		})
		h.run(h.w)
		advance(72 * time.Hour) // a sync that takes three days
		h.g.setHook(nil)
		close(release)
		synctest.Wait()
		if got := h.progress().LastSyncAt; !got.Equal(base) {
			t.Errorf("LastSyncAt = %v, want the sync's start %v", got, base)
		}
		end := base.Add(72 * time.Hour)
		if got := h.progress().LastSyncEnd; !got.Equal(end) {
			t.Errorf("LastSyncEnd = %v, want the sync's end %v", got, end)
		}
		if got := h.w.Status().LastSyncAt; !got.Equal(end) {
			t.Errorf("Status().LastSyncAt = %v, want the sync's end %v", got, end)
		}
		h.g.resetCalls()

		h.syncAgain()

		// Today is 7 December; the last sync fetched up to 4 December.
		wantWindow(t, h.g, day(-1), day(4))
	})
}
