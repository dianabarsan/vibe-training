package garminsync_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata" // Europe/Bucharest without system zone files

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

// base is "now" when each test starts: Friday 4 December 2026, 10:00 UTC.
var base = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// day returns the day offset days from base, YYYY-MM-DD.
func day(offset int) string { return base.AddDate(0, 0, offset).Format(time.DateOnly) }

// monthsAgo returns the day months before base, YYYY-MM-DD.
func monthsAgo(months int) string { return base.AddDate(0, -months, 0).Format(time.DateOnly) }

// lockedBuffer is a log destination safe to read while the worker writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// harness is a worker over a real store and a fake Garmin, inside a synctest
// bubble whose fake clock starts at base.
type harness struct {
	t       *testing.T
	st      *store.Store
	g       *fakeGarmin
	counter *garminsync.RequestCounter
	logs    *lockedBuffer
	now     func() time.Time
	w       *garminsync.Worker
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	start := time.Now()
	h := &harness{
		t:       t,
		st:      st,
		counter: &garminsync.RequestCounter{},
		logs:    &lockedBuffer{},
		now:     func() time.Time { return base.Add(time.Since(start)) },
	}
	h.g = newFakeGarmin(t, h.counter)
	h.w = h.newWorker()
	return h
}

// newWorker returns a fresh worker over the same store and fake, as after a
// restart.
func (h *harness) newWorker() *garminsync.Worker {
	logger := slog.New(slog.NewTextHandler(h.logs, nil))
	return garminsync.New(h.st, h.g, h.counter, time.UTC, logger, h.now)
}

// run starts w.Run and waits until the worker has nothing left to do. The
// returned stop cancels Run and waits for it to return.
func (h *harness) run(w *garminsync.Worker) (stop func()) {
	ctx, cancel := context.WithCancel(h.t.Context())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	synctest.Wait()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	h.t.Cleanup(stop)
	return stop
}

// advance moves the bubble's fake clock on by d and lets the worker settle.
// time.Sleep inside a synctest bubble returns as soon as every goroutine is
// blocked; no real time passes.
func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func (h *harness) progress() store.Progress {
	h.t.Helper()
	p, err := h.st.GetProgress(h.t.Context())
	if err != nil {
		h.t.Fatalf("GetProgress: %v", err)
	}
	return p
}

func (h *harness) setProgress(p store.Progress) {
	h.t.Helper()
	if err := h.st.SetProgress(h.t.Context(), p); err != nil {
		h.t.Fatalf("SetProgress: %v", err)
	}
}

// activityDays returns the stored activities' days, oldest first.
func (h *harness) activityDays() []string {
	h.t.Helper()
	acts, err := h.st.LatestActivities(h.t.Context(), 1000)
	if err != nil {
		h.t.Fatalf("LatestActivities: %v", err)
	}
	var days []string
	for _, a := range acts {
		days = append(days, a.Day)
	}
	slices.Sort(days)
	return days
}

func (h *harness) activityIDs() []int64 {
	h.t.Helper()
	acts, err := h.st.LatestActivities(h.t.Context(), 1000)
	if err != nil {
		h.t.Fatalf("LatestActivities: %v", err)
	}
	var ids []int64
	for _, a := range acts {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return ids
}

func (h *harness) splits(id int64) []store.Split {
	h.t.Helper()
	s, err := h.st.Splits(h.t.Context(), id)
	if err != nil {
		h.t.Fatalf("Splits(%d): %v", id, err)
	}
	return s
}

func (h *harness) events() []store.Event {
	h.t.Helper()
	e, err := h.st.Events(h.t.Context(), 100)
	if err != nil {
		h.t.Fatalf("Events: %v", err)
	}
	return e
}

func (h *harness) healthCounts() map[string]int {
	h.t.Helper()
	c, err := h.st.HealthDayCounts(h.t.Context())
	if err != nil {
		h.t.Fatalf("HealthDayCounts: %v", err)
	}
	return c
}

func (h *harness) wantState(want string) {
	h.t.Helper()
	if got := h.w.Status().State; got != want {
		h.t.Errorf("State = %q, want %q", got, want)
	}
}

// syncedProgress is the progress of a finished backfill whose last sync was
// ago before base.
func syncedProgress(ago time.Duration) store.Progress {
	return store.Progress{
		BackfillFrom:     monthsAgo(12),
		ActivitiesDoneTo: day(0),
		HealthDoneTo:     day(0),
		LastSyncAt:       base.Add(-ago),
	}
}

func TestBackfillStoresTwelveMonths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for i, d := range []string{monthsAgo(13), day(-367), day(-366), day(-200), day(0)} {
			h.g.addActivity(fakeActivity{ID: int64(i + 1), TypeKey: "strength_training", Day: d})
		}
		h.g.addHealthDays(monthsAgo(13), day(-367), day(-366), day(0))

		h.run(h.w)

		// 12 months back is day(-365); one extra day is fetched before it.
		if got, want := h.activityDays(), []string{day(-366), day(-200), day(0)}; !slices.Equal(got, want) {
			t.Errorf("activity days = %v, want %v", got, want)
		}
		wantHealth := map[string]int{store.KindDaily: 2, store.KindSleep: 2, store.KindHRV: 2, store.KindVO2Max: 2}
		if got := h.healthCounts(); fmt.Sprint(got) != fmt.Sprint(wantHealth) {
			t.Errorf("health counts = %v, want %v", got, wantHealth)
		}
		acts := h.g.callsTo(mActivities)
		if len(acts) != 13 {
			t.Errorf("activity requests = %d, want 13 chunks of at most 30 days", len(acts))
		}
		if got, want := acts[0].From, day(-366); got != want {
			t.Errorf("first request from %s, want %s", got, want)
		}
		if got, want := acts[len(acts)-1].To, day(1); got != want {
			t.Errorf("last request to %s, want %s", got, want)
		}
		for _, m := range []string{mDailies, mSleep, mHRV, mVO2Max} {
			if n := len(h.g.callsTo(m)); n != 13 {
				t.Errorf("%s requests = %d, want 13", m, n)
			}
		}
		h.wantState("up_to_date")
		p := h.progress()
		if p.BackfillFrom != day(-365) || p.ActivitiesDoneTo != day(0) || p.HealthDoneTo != day(0) {
			t.Errorf("progress = %+v", p)
		}
		if !p.LastSyncAt.Equal(base) || !h.w.Status().LastSyncAt.Equal(base) {
			t.Errorf("LastSyncAt = %v (status %v), want %v", p.LastSyncAt, h.w.Status().LastSyncAt, base)
		}
	})
}

func TestBackfillResumesAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for i, d := range []string{day(-360), day(-320), day(-280), day(-10)} {
			h.g.addActivity(fakeActivity{ID: int64(i + 1), TypeKey: "strength_training", Day: d})
		}
		ctx, cancel := context.WithCancel(t.Context())
		h.g.setHook(func(ctx context.Context, c call) error {
			if c.Method == mActivities && len(h.g.callsTo(mActivities)) == 3 {
				cancel()
				return ctx.Err()
			}
			return nil
		})
		done := make(chan struct{})
		go func() {
			h.w.Run(ctx)
			close(done)
		}()
		<-done
		firstRun := h.g.callsTo(mActivities)
		if got := h.progress().ActivitiesDoneTo; got != day(-308) {
			t.Fatalf("ActivitiesDoneTo after stop = %s, want %s (end of chunk 2)", got, day(-308))
		}
		if len(h.events()) != 0 {
			t.Errorf("a shutdown was logged as a failure: %+v", h.events())
		}

		h.g.setHook(nil)
		h.g.resetCalls()
		h.w = h.newWorker()
		h.run(h.w)

		resumed := h.g.callsTo(mActivities)
		if got, want := resumed[0].From, day(-308); got != want {
			t.Errorf("resumed from %s, want %s (chunk 3 with its extra day)", got, want)
		}
		for _, c := range resumed {
			if c.From < firstRun[2].From {
				t.Errorf("chunk fetched again after restart: %+v", c)
			}
		}
		if got, want := h.activityIDs(), []int64{1, 2, 3, 4}; !slices.Equal(got, want) {
			t.Errorf("stored activities = %v, want %v", got, want)
		}
		h.wantState("up_to_date")
	})
}

func TestSplitsComputedForRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-3), DistanceM: 2500})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: day(-2)})

		h.run(h.w)

		got := h.splits(1)
		if len(got) != 3 || got[0].DistanceM != 1000 || !got[2].Partial || got[2].DistanceM != 500 {
			t.Errorf("run splits = %+v, want 2 full km and a 500 m partial", got)
		}
		if got[0].DurationS != 300 || got[0].AvgHR != 150 || got[0].Index != 1 {
			t.Errorf("first split = %+v, want 300 s at 150 bpm", got[0])
		}
		if s := h.splits(2); len(s) != 0 {
			t.Errorf("strength splits = %+v, want none", s)
		}
		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the run", calls)
		}
	})
}

func TestTreadmillRunWithoutDistance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "treadmill_running", Day: day(-1)})

		h.run(h.w)
		h.w.Trigger()
		synctest.Wait()

		if s := h.splits(1); len(s) != 0 {
			t.Errorf("splits = %+v, want none", s)
		}
		if n := len(h.g.callsTo(mSeries)); n != 1 {
			t.Errorf("series requests = %d, want 1 (not retried)", n)
		}
		if e := h.events(); len(e) != 0 {
			t.Errorf("events = %+v, want none", e)
		}
		done, total, err := h.st.SplitCounts(t.Context())
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
	})
}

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

func TestDeletedInGarminRemovedWithinWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-30), DistanceM: 1000})
		h.run(h.w)
		if len(h.splits(1)) == 0 {
			t.Fatal("run 1 has no splits before the delete")
		}

		h.g.removeActivity(1)
		h.g.removeActivity(2)
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if got := h.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Errorf("stored activities = %v, want [2] (1 deleted, 2 outside the window)", got)
		}
		if s := h.splits(1); len(s) != 0 {
			t.Errorf("deleted run keeps splits %+v", s)
		}
		done, total, err := h.st.SplitCounts(t.Context())
		if err != nil || done != 1 || total != 1 {
			t.Errorf("SplitCounts = %d/%d, %v; want 1/1", done, total, err)
		}
	})
}

func TestChangedRunGetsNewSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.run(h.w)
		h.g.resetCalls()

		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 2000})
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the changed run", calls)
		}
		if n := len(h.splits(1)); n != 2 {
			t.Errorf("changed run has %d splits, want 2", n)
		}
		if n := len(h.splits(2)); n != 1 {
			t.Errorf("unchanged run has %d splits, want 1", n)
		}
	})
}

func TestRunThatStopsBeingARunLosesSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.run(h.w)
		h.g.resetCalls()

		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "walking", Day: day(-1), DistanceM: 1000})
		advance(time.Hour)
		h.w.Trigger()
		synctest.Wait()

		if s := h.splits(1); len(s) != 0 {
			t.Errorf("former run keeps splits %+v", s)
		}
		if n := len(h.g.callsTo(mSeries)); n != 0 {
			t.Errorf("series requests = %d, want 0", n)
		}
	})
}

// failSeries makes every series request fail with ErrServer while on is true.
func failSeries(h *harness, on *bool) {
	h.g.setHook(func(_ context.Context, c call) error {
		if c.Method == mSeries && *on {
			return fmt.Errorf("garmin: activity %d series: %w", c.ID, garminconnect.ErrServer)
		}
		return nil
	})
}

// syncAgain triggers a sync an hour later and waits for it.
func (h *harness) syncAgain() {
	advance(time.Hour)
	h.w.Trigger()
	synctest.Wait()
}

func TestFailedItemSkippedAfterThreeAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		failing := true
		failSeries(h, &failing)

		h.run(h.w)
		h.wantState("up_to_date")
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems after 1 failure = %d, want 0", n)
		}
		h.syncAgain()
		h.syncAgain()

		events := h.events()
		if len(events) != 3 {
			t.Fatalf("events = %+v, want 3 failures", events)
		}
		for i, e := range events {
			wantAttempt := 3 - i // newest first
			if e.Kind != "failed" || e.Phase != "splits" || e.Item != store.SplitsItem(7) ||
				e.Attempt != wantAttempt || !strings.Contains(e.Reason, "server error") {
				t.Errorf("event %d = %+v", i, e)
			}
		}
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Errorf("SkippedItems = %d, want 1", n)
		}
		h.wantState("up_to_date")
		if !strings.Contains(h.logs.String(), "level=WARN") {
			t.Error("no warning logged for the failures")
		}

		h.syncAgain()
		if n := len(h.g.callsTo(mSeries)); n != 3 {
			t.Errorf("series requests = %d, want 3 (skipped on the 4th sync)", n)
		}

		failing = false
		if err := h.st.ResetSkipped(t.Context()); err != nil {
			t.Fatal(err)
		}
		h.syncAgain()
		if n := len(h.g.callsTo(mSeries)); n != 4 {
			t.Errorf("series requests = %d, want 4 (retried after ResetSkipped)", n)
		}
		if len(h.splits(7)) != 1 {
			t.Error("splits not stored after the retry")
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems after success = %d, want 0", n)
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

// failChunk makes every request of method starting on from fail with ErrServer.
func failChunk(h *harness, method, from string) {
	h.g.setHook(func(_ context.Context, c call) error {
		if c.Method == method && c.From == from {
			return garminconnect.ErrServer
		}
		return nil
	})
}

func TestFailedChunkRetriedThenSkipped(t *testing.T) {
	tests := []struct {
		name   string
		method string
		item   string
	}{
		{"activities", mActivities, "activities:" + day(-336)},
		{"health", mSleep, "sleep:" + day(-336)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
				// The second chunk starts at day(-336) and is fetched from a day earlier.
				failChunk(h, tc.method, day(-337))

				h.run(h.w)
				// The backfill stops at the failed chunk; the other phases go on.
				h.wantState("idle")
				if !h.progress().LastSyncAt.IsZero() {
					t.Error("LastSyncAt set by an incomplete sync")
				}
				if got := h.activityIDs(); tc.method == mActivities && len(got) != 0 {
					t.Errorf("activities after the failed chunk were stored: %v", got)
				}
				h.syncAgain()
				h.wantState("idle")
				h.syncAgain()

				events := h.events()
				if len(events) != 3 || events[0].Item != tc.item || events[0].Attempt != 3 {
					t.Fatalf("events = %+v, want 3 failures of %s", events, tc.item)
				}
				h.wantState("up_to_date")
				if n := h.w.Status().SkippedItems; n != 1 {
					t.Errorf("SkippedItems = %d, want 1", n)
				}
				if len(h.splits(1)) != 1 {
					t.Error("the run after the skipped chunk has no splits")
				}
			})
		})
	}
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

// rangeMethods are the fake's methods that take a day range.
var rangeMethods = []string{mActivities, mDailies, mSleep, mHRV, mVO2Max}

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

func TestSkippedChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-330)})
		// The second chunk, day(-336) to day(-308), is fetched from a day earlier.
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Fatalf("SkippedItems = %d, want 1", n)
		}
		h.g.setHook(nil)
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		var retries []call
		for _, c := range h.g.callsTo(mActivities) {
			if c.From != day(-3) { // the sync window
				retries = append(retries, c)
			}
		}
		if len(retries) != 1 || retries[0].From != day(-337) {
			t.Errorf("activity requests besides the window = %+v, want one for the skipped chunk", retries)
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored activities = %v, want [1]", got)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
		h.wantState("up_to_date")

		// Retried once is enough: the next sync fetches only its window.
		h.g.resetCalls()
		h.syncAgain()
		if calls := h.g.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests on the next sync = %+v, want only the window", calls)
		}
	})
}

func TestSkippedHealthChunkRetriedAfterRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addHealthDays(day(-330))
		failChunk(h, mSleep, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		h.g.setHook(nil)
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if calls := h.g.callsTo(mSleep); len(calls) != 2 || calls[0].From != day(-337) && calls[1].From != day(-337) {
			t.Errorf("sleep requests = %+v, want the window and the skipped chunk", calls)
		}
		if calls := h.g.callsTo(mDailies); len(calls) != 1 {
			t.Errorf("daily requests = %+v, want only the window (the other kinds weren't skipped)", calls)
		}
		if got := h.healthCounts()[store.KindSleep]; got != 1 {
			t.Errorf("sleep days = %d, want 1", got)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
	})
}

func TestRetryOfSkippedChunkFailsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()

		if n := len(h.g.callsTo(mActivities)); n != 2 {
			t.Errorf("activity requests = %d, want 2 (window and one retry)", n)
		}
		if n := h.w.Status().SkippedItems; n != 1 {
			t.Errorf("SkippedItems = %d, want 1 (skipped again)", n)
		}
		h.wantState("up_to_date")
	})
}

// wantOnlyNewYear checks that the range requests since the last resetCalls
// asked only for the added year (base-730 to base-366) and the sync window.
func wantOnlyNewYear(t *testing.T, g *fakeGarmin) {
	t.Helper()
	for _, m := range rangeMethods {
		covered := map[string]bool{}
		for _, c := range g.callsTo(m) {
			switch {
			case c.From == day(-3) && c.To == day(1): // the sync window
			case c.From >= day(-731) && c.To <= day(-365):
				covered[c.From] = true
			default:
				t.Errorf("%s request %s to %s is outside the added year", m, c.From, c.To)
			}
		}
		if !covered[day(-731)] {
			t.Errorf("%s: the added year's first chunk wasn't requested", m)
		}
	}
}

func TestFetchAnotherYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(18), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
		h.g.addHealthDays(monthsAgo(18), day(-1))
		h.run(h.w)
		if got := h.activityIDs(); !slices.Equal(got, []int64{2}) {
			t.Fatalf("stored before = %v, want [2]", got)
		}
		h.g.resetCalls()

		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()

		if got := h.progress().BackfillFrom; got != monthsAgo(24) {
			t.Errorf("BackfillFrom = %s, want %s", got, monthsAgo(24))
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored after = %v, want [1 2]", got)
		}
		if got := h.healthCounts()[store.KindDaily]; got != 2 {
			t.Errorf("daily days = %d, want 2", got)
		}
		wantOnlyNewYear(t, h.g)
		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the older run", calls)
		}
		p := h.progress()
		if p.ActivitiesExtendTo != "" || p.ActivitiesResumeAt != "" || p.HealthExtendTo != "" || p.HealthResumeAt != "" {
			t.Errorf("extension still pending: %+v", p)
		}
		h.wantState("up_to_date")

		// The next sync is back to its window.
		h.g.resetCalls()
		h.syncAgain()
		if calls := h.g.callsTo(mActivities); len(calls) != 1 {
			t.Errorf("activity requests after extending = %+v, want only the window", calls)
		}
	})
}

func TestFetchAnotherYearResumesAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: monthsAgo(20)})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "strength_training", Day: monthsAgo(14)})
		h.g.addHealthDays(monthsAgo(20), monthsAgo(14))
		stop := h.run(h.w)
		h.g.resetCalls()

		// Stop as the third chunk of the added year's activities starts.
		h.g.setHook(func(ctx context.Context, c call) error {
			if c.Method == mActivities && c.From < day(-365) && len(h.g.callsTo(mActivities)) == 3 {
				go stop()
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		})
		advance(time.Hour)
		h.w.FetchAnotherYear()
		synctest.Wait()
		firstRun := h.g.callsTo(mActivities)
		if len(firstRun) != 3 {
			t.Fatalf("activity requests before the stop = %+v, want 3", firstRun)
		}

		h.g.setHook(nil)
		h.w = h.newWorker()
		h.run(h.w)

		wantOnlyNewYear(t, h.g)
		seen := map[string]int{}
		for _, c := range h.g.callsTo(mActivities) {
			seen[c.From]++
		}
		for from, n := range seen {
			if n > 1 && from != firstRun[2].From {
				t.Errorf("activities from %s requested %d times", from, n)
			}
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("stored = %v, want [1 2]", got)
		}
		if got := h.healthCounts()[store.KindSleep]; got != 2 {
			t.Errorf("sleep days = %d, want 2", got)
		}
		h.wantState("up_to_date")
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

func TestThrottleMidHealthChunkSkipsDoneKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addHealthDays(day(-1))
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mHRV && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})

		h.run(h.w)
		advance(5 * time.Minute)

		for m, want := range map[string]int{mDailies: 1, mSleep: 1, mHRV: 2, mVO2Max: 1} {
			if n := len(h.g.callsTo(m)); n != want {
				t.Errorf("%s requests = %d, want %d", m, n, want)
			}
		}
		h.wantState("up_to_date")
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

func TestEveryRetryableChunkRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: day(-300)})
		// Two failed chunks the mark has passed; the earlier one fails again.
		for _, item := range []string{"activities:" + day(-337), "activities:" + day(-308)} {
			if _, err := h.st.RecordFailure(t.Context(), item, "HTTP 500"); err != nil {
				t.Fatal(err)
			}
		}
		failChunk(h, mActivities, day(-338))

		h.run(h.w)

		retried := map[string]bool{}
		for _, c := range h.g.callsTo(mActivities) {
			retried[c.From] = true
		}
		if !retried[day(-338)] || !retried[day(-309)] {
			t.Errorf("activity requests = %+v, want both failed chunks retried", h.g.callsTo(mActivities))
		}
		if got := h.activityIDs(); !slices.Equal(got, []int64{1}) {
			t.Errorf("stored = %v, want [1]", got)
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

func TestStatusShowsLastSyncEndAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		p := syncedProgress(2 * time.Hour)
		p.LastSyncEnd = base.Add(-time.Hour)
		h.setProgress(p)
		h.g.setHook(func(ctx context.Context, _ call) error {
			<-ctx.Done() // hold the first request, so Status is read mid-sync
			return ctx.Err()
		})

		stop := h.run(h.w)

		if got := h.w.Status().LastSyncAt; !got.Equal(p.LastSyncEnd) {
			t.Errorf("Status().LastSyncAt = %v, want the saved end %v", got, p.LastSyncEnd)
		}
		stop()
	})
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

func TestCorruptProgressEndsSync(t *testing.T) {
	tests := []struct {
		name   string
		p      store.Progress
		extend bool
	}{
		{"backfill start", store.Progress{BackfillFrom: "bad"}, false},
		{"activities mark", store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: "bad"}, false},
		{"health mark", store.Progress{BackfillFrom: monthsAgo(12), ActivitiesDoneTo: day(0), HealthDoneTo: "bad"}, false},
		{"backfill start when extending", store.Progress{
			BackfillFrom: "bad", ActivitiesDoneTo: day(0), HealthDoneTo: day(0), LastSyncAt: base.Add(-time.Hour),
		}, true},
		{"extension end", store.Progress{
			BackfillFrom: monthsAgo(24), ActivitiesDoneTo: monthsAgo(20),
			ActivitiesExtendTo: "bad", ActivitiesResumeAt: day(0),
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.setProgress(tc.p)
				if tc.extend {
					h.w.FetchAnotherYear()
				}

				h.run(h.w)

				h.wantState("idle")
				if !strings.Contains(h.logs.String(), "level=ERROR") {
					t.Errorf("corrupt progress not logged as an error: %s", h.logs.String())
				}
			})
		})
	}
}

func TestCorruptFailedItemEndsSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		if _, err := h.st.RecordFailure(t.Context(), "activities:0000", "HTTP 500"); err != nil {
			t.Fatal(err)
		}

		h.run(h.w)

		h.wantState("idle")
		if !strings.Contains(h.logs.String(), "level=ERROR") {
			t.Errorf("corrupt failed item not logged as an error: %s", h.logs.String())
		}
	})
}

func TestThrottleDuringRetryOfSkippedChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		failChunk(h, mActivities, day(-337))
		h.run(h.w)
		h.syncAgain()
		h.syncAgain()
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			if c.Method == mActivities && c.From == day(-337) && !throttled {
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		h.g.resetCalls()

		advance(time.Hour)
		h.w.Refresh()
		synctest.Wait()
		h.wantState("throttled")
		advance(5 * time.Minute)

		var retries int
		for _, c := range h.g.callsTo(mActivities) {
			if c.From == day(-337) {
				retries++
			}
		}
		if retries != 2 {
			t.Errorf("requests for the skipped chunk = %d, want 2 (throttled, then fetched)", retries)
		}
		if n := h.w.Status().SkippedItems; n != 0 {
			t.Errorf("SkippedItems = %d, want 0", n)
		}
		h.wantState("up_to_date")
	})
}

func TestThrottleAfterFailedChunkDoesNotRetryIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.setProgress(syncedProgress(time.Hour))
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(2), DistanceM: 1000})
		// The run is already stored without splits; the window's activities fail.
		throttled := false
		h.g.setHook(func(_ context.Context, c call) error {
			switch {
			case c.Method == mActivities:
				return garminconnect.ErrServer
			case c.Method == mSeries && !throttled:
				throttled = true
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		mustUpsertRun(t, h.st, 1, monthsAgo(2))

		h.run(h.w)
		advance(5 * time.Minute)
		synctest.Wait()

		if n := len(h.g.callsTo(mActivities)); n != 1 {
			t.Errorf("activity requests = %d, want 1 (the failed chunk waits for the next sync)", n)
		}
		if len(h.splits(1)) != 1 {
			t.Error("splits not stored after the throttle")
		}
		h.wantState("idle")
	})
}

// mustUpsertRun stores a 1 km run on day.
func mustUpsertRun(t *testing.T, st *store.Store, id int64, day string) {
	t.Helper()
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertActivity(t.Context(), store.Activity{
		ID: id, StartLocal: start, Day: day, TypeKey: "running", DistanceM: 1000, Raw: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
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
