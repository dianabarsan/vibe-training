package garminsync_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata" // Europe/Bucharest without system zone files

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

// Method names a fakeGarmin call.
const (
	mActivities = "activities"
	mSeries     = "series"
	mDailies    = "dailies"
	mSleep      = "sleep"
	mHRV        = "hrv"
	mVO2Max     = "vo2max"
)

// call is one request the fake received. From and To are YYYY-MM-DD.
type call struct {
	Method   string
	From, To string
	ID       int64
}

// fakeGarmin serves activities and health days from memory and records every
// call. hook, when set, runs first and can block or return an error.
type fakeGarmin struct {
	t       *testing.T
	counter *garminsync.RequestCounter

	mu         sync.Mutex
	activities map[int64]fakeActivity
	healthDays []string
	calls      []call
	hook       func(ctx context.Context, c call) error
}

// fakeActivity is an activity as Garmin would list it.
type fakeActivity struct {
	ID        int64
	TypeKey   string
	Day       string // local start day, YYYY-MM-DD
	DistanceM float64
}

func newFakeGarmin(t *testing.T, counter *garminsync.RequestCounter) *fakeGarmin {
	return &fakeGarmin{t: t, counter: counter, activities: map[int64]fakeActivity{}}
}

func (f *fakeGarmin) addActivity(a fakeActivity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activities[a.ID] = a
}

func (f *fakeGarmin) removeActivity(id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.activities, id)
}

func (f *fakeGarmin) addHealthDays(days ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.healthDays = append(f.healthDays, days...)
}

func (f *fakeGarmin) setHook(h func(ctx context.Context, c call) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = h
}

// callsTo returns the calls made to method so far.
func (f *fakeGarmin) callsTo(method string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeGarmin) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeGarmin) resetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

// begin records c, counts it as a request and runs the hook.
func (f *fakeGarmin) begin(ctx context.Context, c call) error {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	hook := f.hook
	f.mu.Unlock()
	garminsync.CountRequest(f.counter)
	if hook != nil {
		return hook(ctx, c)
	}
	return nil
}

func rangeCall(method string, from, to time.Time) call {
	return call{Method: method, From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}
}

func (f *fakeGarmin) Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error) {
	c := rangeCall(mActivities, from, to)
	if err := f.begin(ctx, c); err != nil {
		return nil, err
	}
	f.mu.Lock()
	var entries []string
	for _, a := range f.activities {
		if a.Day >= c.From && a.Day <= c.To {
			entries = append(entries, activityJSON(a))
		}
	}
	f.mu.Unlock()
	return decodeActivities(f.t, entries...), nil
}

func (f *fakeGarmin) Series(ctx context.Context, id int64) (garminconnect.ActivitySeries, error) {
	if err := f.begin(ctx, call{Method: mSeries, ID: id}); err != nil {
		return garminconnect.ActivitySeries{}, err
	}
	f.mu.Lock()
	body := seriesJSON(f.activities[id].DistanceM)
	f.mu.Unlock()
	var s garminconnect.ActivitySeries
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		f.t.Errorf("decode series: %v", err)
	}
	return s, nil
}

// healthRange records a range call and returns the health days in it, each
// built by entry and the list wrapped by envelope, decoded by fetch.
func healthRange[T any](ctx context.Context, f *fakeGarmin, method string, from, to time.Time,
	entry func(day string) string, envelope string,
	fetch func(c *garminconnect.Client, ctx context.Context, from, to time.Time) ([]T, error)) ([]T, error) {
	c := rangeCall(method, from, to)
	if err := f.begin(ctx, c); err != nil {
		return nil, err
	}
	f.mu.Lock()
	var entries []string
	for _, d := range f.healthDays {
		if d >= c.From && d <= c.To {
			entries = append(entries, entry(d))
		}
	}
	f.mu.Unlock()
	body := fmt.Sprintf(envelope, "["+strings.Join(entries, ",")+"]")
	// One day, so the library sends a single request whatever its range limit.
	out, err := fetch(viaLibrary(body), ctx, base, base)
	if err != nil {
		f.t.Errorf("decode %s: %v", method, err)
	}
	return out, nil
}

func calendarDate(day string) string { return fmt.Sprintf(`{"calendarDate":%q}`, day) }

func (f *fakeGarmin) Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error) {
	return healthRange(ctx, f, mDailies, from, to, calendarDate, `{"data":%s}`, (*garminconnect.Client).DailySummaries)
}

func (f *fakeGarmin) Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error) {
	return healthRange(ctx, f, mSleep, from, to, calendarDate, `%s`, (*garminconnect.Client).SleepRange)
}

func (f *fakeGarmin) HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error) {
	return healthRange(ctx, f, mHRV, from, to, calendarDate, `{"hrvSummaries":%s}`, (*garminconnect.Client).HRVRange)
}

func (f *fakeGarmin) VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
	entry := func(day string) string { return fmt.Sprintf(`{"generic":{"calendarDate":%q,"vo2MaxValue":50}}`, day) }
	vo2 := func(c *garminconnect.Client, ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
		return c.VO2Max(ctx, from, to)
	}
	return healthRange(ctx, f, mVO2Max, from, to, entry, `%s`, vo2)
}

// activityJSON is a in Garmin's activity list format, starting at 07:00 local
// time in UTC+2.
func activityJSON(a fakeActivity) string {
	return fmt.Sprintf(`{"activityId":%d,"activityName":"Activity %d","activityType":{"typeKey":%q},
		"startTimeLocal":"%s 07:00:00","startTimeGMT":"%s 05:00:00","distance":%g,"duration":1800,"averageHR":140}`,
		a.ID, a.ID, a.TypeKey, a.Day, a.Day, a.DistanceM)
}

// decodeActivities decodes activity list entries the way the library decodes
// Garmin's response, raw JSON included.
func decodeActivities(t *testing.T, entries ...string) []garminconnect.Activity {
	body := "[" + strings.Join(entries, ",") + "]"
	out, err := viaLibrary(body).Activities(context.Background(), garminconnect.ActivitiesOptions{})
	if err != nil {
		t.Errorf("decode activities: %v", err)
	}
	return out
}

// seriesJSON is a steady activity covering distanceM metres in Garmin's
// per-second details format, one sample every 100 m at 5:00/km.
func seriesJSON(distanceM float64) string {
	rows := []string{}
	for d := 0.0; d <= distanceM; d += 100 {
		rows = append(rows, fmt.Sprintf(`{"metrics":[%g,%g,150]}`, d*0.3, d))
	}
	if distanceM == 0 {
		rows = append(rows, `{"metrics":[600,0,90]}`)
	}
	return fmt.Sprintf(`{"metricDescriptors":[{"key":"sumDuration","metricsIndex":0},
		{"key":"sumDistance","metricsIndex":1},{"key":"directHeartRate","metricsIndex":2}],
		"activityDetailMetrics":[%s],"metricsCount":%d,"totalMetricsCount":%d}`,
		strings.Join(rows, ","), len(rows), len(rows))
}

// viaLibrary returns a library client that answers every request with body
// without touching the network, so fake responses are decoded exactly as
// Garmin's are.
func viaLibrary(body string) *garminconnect.Client {
	answer := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	return garminconnect.New(
		garminconnect.WithTokenSource(staticToken{}),
		garminconnect.WithHTTPClient(&http.Client{Transport: answer}),
	)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// staticToken is a token source that never calls Garmin.
type staticToken struct{}

func (staticToken) AccessToken(context.Context) (string, error) { return "token", nil }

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

// failChunk makes every request of method starting on from fail with ErrServer.
func failChunk(h *harness, method, from string) {
	h.g.setHook(func(_ context.Context, c call) error {
		if c.Method == method && c.From == from {
			return garminconnect.ErrServer
		}
		return nil
	})
}

// rangeMethods are the fake's methods that take a day range.
var rangeMethods = []string{mActivities, mDailies, mSleep, mHRV, mVO2Max}
