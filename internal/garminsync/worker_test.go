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
		if got := h.progress().ActivitiesDoneTo; got != day(-306) {
			t.Fatalf("ActivitiesDoneTo after stop = %s, want %s (end of chunk 2)", got, day(-306))
		}
		if len(h.events()) != 0 {
			t.Errorf("a shutdown was logged as a failure: %+v", h.events())
		}

		h.g.setHook(nil)
		h.g.resetCalls()
		h.w = h.newWorker()
		h.run(h.w)

		resumed := h.g.callsTo(mActivities)
		if got, want := resumed[0].From, day(-306); got != want {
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
		{"activities", mActivities, "activities:" + day(-335)},
		{"health", mSleep, "sleep:" + day(-335)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: day(-1), DistanceM: 1000})
				// The second chunk starts at day(-335) and is fetched from a day earlier.
				failChunk(h, tc.method, day(-336))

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

func TestFetchAnotherYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.g.addActivity(fakeActivity{ID: 1, TypeKey: "running", Day: monthsAgo(18), DistanceM: 1000})
		h.g.addActivity(fakeActivity{ID: 2, TypeKey: "running", Day: day(-1), DistanceM: 1000})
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
		// 24 months back is day(-730); one extra day is fetched before it.
		if got := h.g.callsTo(mActivities)[0].From; got != day(-731) {
			t.Errorf("first request from %s, want %s", got, day(-731))
		}
		if calls := h.g.callsTo(mSeries); len(calls) != 1 || calls[0].ID != 1 {
			t.Errorf("series requests = %+v, want only the older run", calls)
		}
		h.wantState("up_to_date")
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
		{"backfill start when extending", store.Progress{BackfillFrom: "bad"}, true},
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
