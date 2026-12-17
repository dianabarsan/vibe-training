package garminsync_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata"

	// Europe/Bucharest without system zone files
	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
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
	t *testing.T
	// requests counts the calls made since the last ResetRequestCount.
	requests atomic.Int64

	mutex      sync.Mutex
	activities map[int64]fakeActivity
	healthDays []string
	calls      []call
	hook       func(ctx context.Context, made call) error
}

// fakeActivity is an activity as Garmin would list it.
type fakeActivity struct {
	ID        int64
	TypeKey   string
	TypeID    int64  // Garmin's typeId; 0 leaves it out
	ParentID  int64  // Garmin's parentTypeId; 0 leaves it out
	Day       string // local start day, YYYY-MM-DD
	DistanceM float64
}

func newFakeGarmin(t *testing.T) *fakeGarmin {
	return &fakeGarmin{t: t, activities: map[int64]fakeActivity{}}
}

func (fake *fakeGarmin) RequestCount() int { return int(fake.requests.Load()) }

func (fake *fakeGarmin) ResetRequestCount() { fake.requests.Store(0) }

func (fake *fakeGarmin) addActivity(activity fakeActivity) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.activities[activity.ID] = activity
}

func (fake *fakeGarmin) removeActivity(id int64) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.activities, id)
}

func (fake *fakeGarmin) addHealthDays(days ...string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.healthDays = append(fake.healthDays, days...)
}

func (fake *fakeGarmin) setHook(hook func(ctx context.Context, made call) error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hook = hook
}

// callsTo returns the calls made to method so far.
func (fake *fakeGarmin) callsTo(method string) []call {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	var out []call
	for _, call := range fake.calls {
		if call.Method == method {
			out = append(out, call)
		}
	}
	return out
}

func (fake *fakeGarmin) totalCalls() int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return len(fake.calls)
}

func (fake *fakeGarmin) resetCalls() {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.calls = nil
}

// begin records call, counts it as a request and runs the hook.
func (fake *fakeGarmin) begin(ctx context.Context, call call) error {
	fake.mutex.Lock()
	fake.calls = append(fake.calls, call)
	hook := fake.hook
	fake.mutex.Unlock()
	fake.requests.Add(1)
	if hook != nil {
		return hook(ctx, call)
	}
	return nil
}

func rangeCall(method string, from, to time.Time) call {
	return call{Method: method, From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}
}

func (fake *fakeGarmin) Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error) {
	call := rangeCall(mActivities, from, to)
	if err := fake.begin(ctx, call); err != nil {
		return nil, err
	}
	fake.mutex.Lock()
	var entries []string
	for _, activity := range fake.activities {
		if activity.Day >= call.From && activity.Day <= call.To {
			entries = append(entries, activityJSON(activity))
		}
	}
	fake.mutex.Unlock()
	return decodeActivities(fake.t, entries...), nil
}

func (fake *fakeGarmin) Series(ctx context.Context, id int64) (garminconnect.ActivitySeries, error) {
	if err := fake.begin(ctx, call{Method: mSeries, ID: id}); err != nil {
		return garminconnect.ActivitySeries{}, err
	}
	fake.mutex.Lock()
	body := seriesJSON(fake.activities[id].DistanceM)
	fake.mutex.Unlock()
	var series garminconnect.ActivitySeries
	if err := json.Unmarshal([]byte(body), &series); err != nil {
		fake.t.Errorf("decode series: %v", err)
	}
	return series, nil
}

// healthRange records a range call and returns the health days in it, each
// built by entry and the list wrapped by envelope, decoded by fetch.
func healthRange[Entry any](
	ctx context.Context,
	fake *fakeGarmin,
	method string,
	from, to time.Time,
	entry func(day string) string,
	envelope string,
	fetch func(api *garminconnect.Client, ctx context.Context, from, to time.Time) ([]Entry, error),
) ([]Entry, error) {
	call := rangeCall(method, from, to)
	if err := fake.begin(ctx, call); err != nil {
		return nil, err
	}
	fake.mutex.Lock()
	var entries []string
	for _, healthDay := range fake.healthDays {
		if healthDay >= call.From && healthDay <= call.To {
			entries = append(entries, entry(healthDay))
		}
	}
	fake.mutex.Unlock()
	body := fmt.Sprintf(envelope, "["+strings.Join(entries, ",")+"]")
	// One day, so the library sends a single request whatever its range limit.
	out, err := fetch(viaLibrary(body), ctx, base, base)
	if err != nil {
		fake.t.Errorf("decode %s: %v", method, err)
	}
	return out, nil
}

func calendarDate(day string) string { return fmt.Sprintf(`{"calendarDate":%q}`, day) }

func (fake *fakeGarmin) Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error) {
	return healthRange(ctx, fake, mDailies, from, to, calendarDate, `{"data":%s}`, (*garminconnect.Client).DailySummaries)
}

func (fake *fakeGarmin) Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error) {
	return healthRange(ctx, fake, mSleep, from, to, calendarDate, `%s`, (*garminconnect.Client).SleepRange)
}

func (fake *fakeGarmin) HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error) {
	return healthRange(ctx, fake, mHRV, from, to, calendarDate, `{"hrvSummaries":%s}`, (*garminconnect.Client).HRVRange)
}

func (fake *fakeGarmin) VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
	entry := func(day string) string {
		return fmt.Sprintf(
			`{
  "generic": {
    "calendarDate": %q,
    "vo2MaxValue": 50
  }
}`,
			day,
		)
	}
	vo2 := func(api *garminconnect.Client, ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
		return api.VO2Max(ctx, from, to)
	}
	return healthRange(ctx, fake, mVO2Max, from, to, entry, `%s`, vo2)
}

// activityJSON is a in Garmin's activity list format, starting at 07:00 local
// time in UTC+2.
func activityJSON(activity fakeActivity) string {
	return fmt.Sprintf(
		`{
  "activityId": %d,
  "activityName": "activities.Activity %d",
  "activityType": {
    "typeId": %d,
    "typeKey": %q,
    "parentTypeId": %d
  },
  "startTimeLocal": "%s 07:00:00",
  "startTimeGMT": "%s 05:00:00",
  "distance": %g,
  "duration": 1800,
  "averageHR": 140
}`,
		activity.ID,
		activity.ID,
		activity.TypeID,
		activity.TypeKey,
		activity.ParentID,
		activity.Day,
		activity.Day,
		activity.DistanceM,
	)
}

// decodeActivities decodes activity list entries the way the library decodes
// Garmin's response, raw JSON included.
func decodeActivities(t *testing.T, entries ...string) []garminconnect.Activity {
	body := "[" + strings.Join(entries, ",") + "]"
	out, err := viaLibrary(body).Activities(t.Context(), garminconnect.ActivitiesOptions{})
	if err != nil {
		t.Errorf("decode activities: %v", err)
	}
	return out
}

// seriesJSON is a steady activity covering distanceM metres in Garmin's
// per-second details format, one sample every 100 m at 5:00/km,
// climbing 2 m per 100 m.
func seriesJSON(distanceM float64) string {
	rows := []string{}
	for distance := 0.0; distance <= distanceM; distance += 100 {
		rows = append(
			rows,
			fmt.Sprintf(
				`{
  "metrics": [
    %g,
    %g,
    150,
    %g
  ]
}`,
				distance*0.3,
				distance,
				distance*0.02,
			),
		)
	}
	if distanceM == 0 {
		rows = append(
			rows,
			`{
  "metrics": [
    600,
    0,
    90,
    0
  ]
}`,
		)
	}
	return fmt.Sprintf(
		`{
  "metricDescriptors": [
    {
      "key": "sumDuration",
      "metricsIndex": 0
    },
    {
      "key": "sumDistance",
      "metricsIndex": 1
    },
    {
      "key": "directHeartRate",
      "metricsIndex": 2
    },
    {
      "key": "directElevation",
      "metricsIndex": 3
    }
  ],
  "activityDetailMetrics": [
    %s
  ],
  "metricsCount": %d,
  "totalMetricsCount": %d
}`,
		strings.Join(rows, ","),
		len(rows),
		len(rows),
	)
}

// viaLibrary returns a library client that answers every request with body
// without touching the network, so fake responses are decoded exactly as
// Garmin's are.
func viaLibrary(body string) *garminconnect.Client {
	answer := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})
	return garminconnect.New(
		garminconnect.WithTokenSource(staticToken{}),
		garminconnect.WithHTTPClient(&http.Client{Transport: answer}),
	)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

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
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.Write(data)
}

func (buffer *lockedBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.String()
}

// harness is a worker over a real store and a fake Garmin, inside a synctest
// bubble whose fake clock starts at base.
type harness struct {
	t        *testing.T
	database *db.DB
	path     string // the store's file
	fake     *fakeGarmin
	logs     *lockedBuffer
	now      func() time.Time
	worker   *garminsync.Worker
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	database, err := db.Open(t.Context(), path, time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	start := time.Now()
	built := &harness{
		t:        t,
		database: database,
		path:     path,
		logs:     &lockedBuffer{},
		now:      func() time.Time { return base.Add(time.Since(start)) },
	}
	built.fake = newFakeGarmin(t)
	built.worker = built.newWorker()
	return built
}

// newWorker returns a fresh worker over the same store and fake, as after a
// restart.
func (harness *harness) newWorker() *garminsync.Worker {
	logger := slog.New(slog.NewTextHandler(harness.logs, nil))
	return garminsync.New(harness.database, harness.fake, time.UTC, logger, harness.now)
}

// run starts worker.Run and waits until the worker has nothing left to do. The
// returned stop cancels Run and waits for it to return.
func (harness *harness) run(worker *garminsync.Worker) (stop func()) {
	ctx, cancel := context.WithCancel(harness.t.Context())
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()
	synctest.Wait()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	harness.t.Cleanup(stop)
	return stop
}

// advance moves the bubble's fake clock on by duration and lets the worker settle.
// time.Sleep inside a synctest bubble returns as soon as every goroutine is
// blocked; no real time passes.
func advance(duration time.Duration) {
	time.Sleep(duration)
	synctest.Wait()
}

func (harness *harness) progress() garminsync.Progress {
	harness.t.Helper()
	progress, err := garminsync.GetProgress(harness.t.Context(), harness.database)
	if err != nil {
		harness.t.Fatalf("GetProgress: %v", err)
	}
	return progress
}

func (harness *harness) setProgress(progress garminsync.Progress) {
	harness.t.Helper()
	if err := garminsync.SetProgress(harness.t.Context(), harness.database, progress); err != nil {
		harness.t.Fatalf("SetProgress: %v", err)
	}
}

// activityDays returns the stored activities' days, oldest first.
func (harness *harness) activityDays() []string {
	harness.t.Helper()
	acts, err := activities.Latest(harness.t.Context(), harness.database, 1000)
	if err != nil {
		harness.t.Fatalf("activities.Latest: %v", err)
	}
	var days []string
	for _, activity := range acts {
		days = append(days, activity.Day)
	}
	slices.Sort(days)
	return days
}

// activities returns the stored activities, newest first.
func (harness *harness) activities() []activities.Activity {
	harness.t.Helper()
	acts, err := activities.Latest(harness.t.Context(), harness.database, 1000)
	if err != nil {
		harness.t.Fatalf("activities.Latest: %v", err)
	}
	return acts
}

func (harness *harness) activityIDs() []int64 {
	harness.t.Helper()
	acts, err := activities.Latest(harness.t.Context(), harness.database, 1000)
	if err != nil {
		harness.t.Fatalf("activities.Latest: %v", err)
	}
	var ids []int64
	for _, activity := range acts {
		ids = append(ids, activity.ID)
	}
	slices.Sort(ids)
	return ids
}

func (harness *harness) splits(id int64) []activities.Split {
	harness.t.Helper()
	splits, err := activities.Splits(harness.t.Context(), harness.database, id)
	if err != nil {
		harness.t.Fatalf("Splits(%d): %v", id, err)
	}
	return splits
}

// syncRows returns the recorded syncs, newest first.
func (harness *harness) syncRows() []garminsync.Sync {
	harness.t.Helper()
	rows, err := garminsync.Syncs(harness.t.Context(), harness.database, 100)
	if err != nil {
		harness.t.Fatalf("Syncs: %v", err)
	}
	return rows
}

// durationOf reads the duration_ms of syncs row id; Valid is false when NULL.
func (harness *harness) durationOf(id int64) sql.NullInt64 {
	harness.t.Helper()
	conn, err := sql.Open("sqlite", harness.path)
	if err != nil {
		harness.t.Fatalf("sql.Open: %v", err)
	}
	defer conn.Close()
	var duration sql.NullInt64
	if err := conn.QueryRowContext(harness.t.Context(), `SELECT duration_ms FROM syncs WHERE id = ?`, id).Scan(&duration); err != nil {
		harness.t.Fatalf("read duration of sync %d: %v", id, err)
	}
	return duration
}

// lastSync returns the newest recorded sync.
func (harness *harness) lastSync() garminsync.Sync {
	harness.t.Helper()
	rows := harness.syncRows()
	if len(rows) == 0 {
		harness.t.Fatal("no sync recorded")
	}
	return rows[0]
}

// syncErrors returns the recorded sync errors, newest first.
func (harness *harness) syncErrors() []errorlog.Error {
	harness.t.Helper()
	found, err := errorlog.Recent(harness.t.Context(), harness.database.SQL(), "sync", 100)
	if err != nil {
		harness.t.Fatalf("Errors: %v", err)
	}
	return found
}

// errorByID returns the recorded sync error with id.
func (harness *harness) errorByID(id int64) errorlog.Error {
	harness.t.Helper()
	for _, found := range harness.syncErrors() {
		if found.ID == id {
			return found
		}
	}
	harness.t.Fatalf("no sync error %d in %+v", id, harness.syncErrors())
	return errorlog.Error{}
}

// errorDetail is the detail JSON of a sync error about an item.
type errorDetail struct {
	Phase         string `json:"phase"`
	Item          string `json:"item"`
	Attempt       int    `json:"attempt"`
	RequestsSoFar int    `json:"requests_so_far"`
}

// detailOf decodes the detail JSON of recorded.
func detailOf(t *testing.T, recorded errorlog.Error) errorDetail {
	t.Helper()
	var detail errorDetail
	if err := json.Unmarshal([]byte(recorded.Detail), &detail); err != nil {
		t.Fatalf("detail %q: %v", recorded.Detail, err)
	}
	return detail
}

// wantFailedWith checks that row failed with an error of code and returns it.
func (harness *harness) wantFailedWith(row garminsync.Sync, code string) errorlog.Error {
	harness.t.Helper()
	if row.Outcome != "failed" || row.ErrorID == 0 {
		harness.t.Fatalf("sync = %+v, want failed with an error", row)
	}
	recorded := harness.errorByID(row.ErrorID)
	if recorded.Code != code || recorded.LinkID != row.ID {
		harness.t.Errorf("error = %+v, want code %s linked to sync %d", recorded, code, row.ID)
	}
	return recorded
}

func (harness *harness) healthCounts() map[string]int {
	harness.t.Helper()
	counts, err := health.Counts(harness.t.Context(), harness.database)
	if err != nil {
		harness.t.Fatalf("HealthDayCounts: %v", err)
	}
	return counts
}

func (harness *harness) wantState(want string) {
	harness.t.Helper()
	if got := harness.worker.Status(harness.t.Context()).State; got != want {
		harness.t.Errorf("State = %q, want %q", got, want)
	}
}

// syncedProgress is the progress of a finished backfill whose last sync was
// ago before base.
func syncedProgress(ago time.Duration) garminsync.Progress {
	return garminsync.Progress{
		BackfillFrom:     monthsAgo(12),
		ActivitiesDoneTo: day(0),
		HealthDoneTo:     day(0),
		LastSyncAt:       base.Add(-ago),
	}
}

// failSeries makes every series request fail with ErrServer while *failing is true.
func failSeries(harness *harness, failing *bool) {
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == mSeries && *failing {
			return fmt.Errorf("garmin: activity %d series: %w", call.ID, garminconnect.ErrServer)
		}
		return nil
	})
}

// syncAgain triggers a sync an hour later and waits for it.
func (harness *harness) syncAgain() {
	advance(time.Hour)
	harness.worker.Sync(garminsync.TriggerTimer)
	synctest.Wait()
}

// failChunk makes every request of method starting on from fail with ErrServer.
func failChunk(harness *harness, method, from string) {
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == method && call.From == from {
			return garminconnect.ErrServer
		}
		return nil
	})
}

// rangeMethods are the fake's methods that take a day range.
var rangeMethods = []string{mActivities, mDailies, mSleep, mHRV, mVO2Max}

// fetchAnotherYearLater presses "Fetch another year" an hour on and waits
// for the worker to settle.
func (harness *harness) fetchAnotherYearLater() {
	advance(time.Hour)
	harness.worker.FetchAnotherYear()
	synctest.Wait()
}

// wantBackfillFrom checks the saved backfill start.
func (harness *harness) wantBackfillFrom(want string) {
	harness.t.Helper()
	if got := harness.progress().BackfillFrom; got != want {
		harness.t.Errorf("BackfillFrom = %s, want %s", got, want)
	}
}

// restart replaces the worker with a fresh one over the same store, as after
// an app restart, and runs it until it settles.
func (harness *harness) restart() {
	harness.fake.setHook(nil)
	harness.fake.resetCalls()
	harness.worker = harness.newWorker()
	harness.run(harness.worker)
}

// restartLater starts a new worker an hour on, as after a restart, keeping
// the fake's hook and calls.
func (harness *harness) restartLater() {
	advance(time.Hour)
	harness.worker = harness.newWorker()
	harness.run(harness.worker)
}

// failSyncStarts makes recording a sync start fail while failing is true,
// through a trigger on the syncs table; the store works otherwise.
func (harness *harness) failSyncStarts(failing bool) {
	harness.t.Helper()
	statement := `DROP TRIGGER IF EXISTS fail_sync_start`
	if failing {
		statement = `CREATE TRIGGER fail_sync_start BEFORE INSERT ON syncs BEGIN SELECT RAISE(ABORT, 'no syncs'); END`
	}
	conn, err := sql.Open("sqlite", harness.path)
	if err != nil {
		harness.t.Fatalf("sql.Open: %v", err)
	}
	if _, err := conn.ExecContext(harness.t.Context(), statement); err != nil {
		harness.t.Fatalf("%s: %v", statement, err)
	}
	if err := conn.Close(); err != nil {
		harness.t.Fatalf("close: %v", err)
	}
}

// wantSkipped checks the skipped items shown by Status.
func (harness *harness) wantSkipped(want int) {
	harness.t.Helper()
	if got := harness.worker.Status(harness.t.Context()).SkippedItems; got != want {
		harness.t.Errorf("SkippedItems = %d, want %d", got, want)
	}
}

// throttleOnce makes the first call to method fail with ErrRateLimited.
func throttleOnce(harness *harness, method string) {
	throttled := false
	harness.fake.setHook(func(_ context.Context, call call) error {
		if call.Method == method && !throttled {
			throttled = true
			return fmt.Errorf("garmin: daily summaries: %w", garminconnect.ErrRateLimited)
		}
		return nil
	})
}

// holdActivitiesFrom makes activity requests from day from wait until their
// context ends.
func holdActivitiesFrom(harness *harness, from string) {
	harness.fake.setHook(func(ctx context.Context, call call) error {
		if call.Method == mActivities && call.From == from {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
}

// toolResult is one tool call as the model would see it, before the chat
// runner's size cut: the JSON body, or the error code and message.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
}

// testTools runs garminsync's tools by name.
type testTools map[string]llmtools.Tool

// newTools opens an empty database and returns garminsync's tools over it, in
// testZone.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone()}, Now: time.Now}
	tools := testTools{}
	for _, tool := range garminsync.BuildTools(env, nil, nil) {
		tools[tool.Spec.Name] = tool
	}
	return tools, database
}

// Run calls the tool name with arguments and encodes its body the way the
// chat runner does: a list as an object under its key.
func (tools testTools) Run(t *testing.T, name, arguments string) toolResult {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Fatalf("no tool %q", name)
	}
	body, err := tool.Run(t.Context(), 0, arguments)
	if err != nil {
		code := "read_failed"
		if failure, ok := errors.AsType[*llmtools.Error](err); ok {
			code = failure.Code
		}
		content, _ := json.Marshal(map[string]string{"error": err.Error()})
		return toolResult{Content: string(content), ErrCode: code, ErrMessage: err.Error()}
	}
	if list, ok := body.(llmtools.List); ok {
		object := map[string]any{list.Key: list.Items}
		maps.Copy(object, list.Fields)
		body = object
	}
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("%s body does not encode: %v", name, err)
	}
	return toolResult{Content: string(content)}
}

// runTool runs a tool that must succeed and decodes its result.
func runTool(t *testing.T, tools testTools, name, arguments string) map[string]any {
	t.Helper()
	result := tools.Run(t, name, arguments)
	if result.ErrCode != "" {
		t.Fatalf("%s(%s): %s: %s", name, arguments, result.ErrCode, result.ErrMessage)
	}
	return decode(t, result.Content)
}

// runFailing runs a tool that must fail with code.
func runFailing(t *testing.T, tools testTools, name, arguments, code string) {
	t.Helper()
	if result := tools.Run(t, name, arguments); result.ErrCode != code {
		t.Fatalf("%s(%s) code = %q, want %q (content %s)", name, arguments, result.ErrCode, code, result.Content)
	}
}

// at is a local time in testZone.
func at(day, clock string) time.Time {
	moment, err := time.ParseInLocation(time.DateTime, day+" "+clock, testZone())
	if err != nil {
		panic(err)
	}
	return moment
}

// addHealth stores one health day of healthType.
func addHealth(t *testing.T, database *db.DB, healthType, day, raw string) {
	t.Helper()
	if err := health.UpsertDay(t.Context(), database, healthType, day, json.RawMessage(raw)); err != nil {
		t.Fatalf("UpsertHealthDay %s %s: %v", healthType, day, err)
	}
}

func decode(t *testing.T, content string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, content)
	}
	return body
}

// items returns the list under key in a decoded result.
func items(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := body[key].([]any)
	if !ok {
		t.Fatalf("result has no list %q: %v", key, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// wantKeys checks that item has exactly the keys in want.
func wantKeys(t *testing.T, item map[string]any, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(item))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("keys = %v\nwant %v", got, want)
	}
}

// wantValues checks the listed values in item, compared as JSON.
func wantValues(t *testing.T, item map[string]any, want map[string]any) {
	t.Helper()
	for key, value := range want {
		got, _ := json.Marshal(item[key])
		expected, _ := json.Marshal(value)
		if string(got) != string(expected) {
			t.Errorf("%s = %s, want %s", key, got, expected)
		}
	}
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) { //nolint:unparam // same helper in every package with tools
	t.Helper()
	if spec.Description != description {
		t.Errorf("%s description = %q\nwant %q", spec.Name, spec.Description, description)
	}
	var got, want bytes.Buffer
	if err := json.Compact(&got, spec.Parameters); err != nil {
		t.Fatalf("%s parameters are not JSON: %v", spec.Name, err)
	}
	if err := json.Compact(&want, []byte(parameters)); err != nil {
		t.Fatalf("want parameters are not JSON: %v", err)
	}
	if got.String() != want.String() {
		t.Errorf("%s parameters = %s\nwant %s", spec.Name, got.String(), want.String())
	}
}

// openStore opens a fresh database in a temporary folder and closes it after
// the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return database
}

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location {
	return time.FixedZone("test", 2*3600)
}

func run(id int64, day string) activities.Activity {
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err) // a typo in a test literal
	}
	return activities.Activity{
		ID:         id,
		StartLocal: start.Add(7 * time.Hour),
		Day:        day,
		TypeKey:    "running",
		Name:       "Morning Run",
		DistanceM:  10000,
		DurationS:  3000,
		AvgHR:      150,
		Raw:        json.RawMessage(`{"activityId":1}`),
	}
}

func mustUpsert(t *testing.T, database *db.DB, activity activities.Activity) bool {
	t.Helper()
	changed, err := activities.Upsert(t.Context(), database, activity)
	if err != nil {
		t.Fatalf("activities.Upsert(%d): %v", activity.ID, err)
	}
	return changed
}

func recordError(t *testing.T, database *db.DB, entry errorlog.Error) int64 {
	t.Helper()
	id, err := errorlog.Add(t.Context(), database.SQL(), entry)
	if err != nil {
		t.Fatalf("errorlog.Add: %v", err)
	}
	return id
}

// sleepJSON is the night that ends on day, from 23:30 to 07:15 local.
func sleepJSON(day string) string {
	start := at(day, "23:30:00").AddDate(0, 0, -1).UnixMilli()
	end := at(day, "07:15:00").UnixMilli()
	return fmt.Sprintf(
		`{
  "id": 1764711000000,
  "userProfilePK": 999,
  "calendarDate": %q,
  "sleepTimeSeconds": 27029,
  "napTimeSeconds": 1200,
  "sleepWindowConfirmed": true,
  "sleepStartTimestampGMT": %d,
  "sleepEndTimestampGMT": %d,
  "deepSleepSeconds": 5400,
  "sleepQualityTypePK": null,
  "averageSpO2Value": 94.6,
  "lowestSpO2Value": 88,
  "averageRespirationValue": 14.2,
  "lowestRespirationValue": 10.0,
  "highestRespirationValue": 19.0,
  "avgSleepStress": 18.5,
  "avgHeartRate": 52.0,
  "sleepScoreFeedback": "POSITIVE_DEEP",
  "sleepScoreInsight": "NONE",
  "sleepScorePersonalizedInsight": "NOT_AVAILABLE",
  "sleepScores": {
    "overall": {
      "value": 81,
      "qualifierKey": "GOOD"
    },
    "stress": {
      "qualifierKey": "FAIR"
    }
  },
  "sleepNeed": {
    "userProfilePk": 999,
    "deviceId": 3001,
    "baseline": 480,
    "feedback": "NO_CHANGE"
  },
  "sleepLevels": [
    {
      "startGMT": "2026-12-02T21:30:00.0",
      "activityLevel": 1.0
    }
  ],
  "sleepMovement": [
    {
      "startGMT": "2026-12-02T21:31:00.0",
      "activityLevel": 0.0
    }
  ]
}`,
		day,
		start,
		end,
	)
}

// emptySleepJSON is a day Garmin returned without a night.
const emptySleepJSON = `{
  "id": null,
  "userProfilePK": null,
  "calendarDate": null,
  "sleepTimeSeconds": null,
  "sleepScores": null,
  "deviceRemCapable": true
}`

const dailyJSON = `{
  "uuid": "a1",
  "userProfilePk": 999,
  "calendarDate": "2026-12-03",
  "source": "GARMIN",
  "movement": {
    "steps": {
      "goal": 8000,
      "value": 12345,
      "distanceInMeters": 9800.5
    },
    "floorsAscended": {
      "value": 12
    },
    "floorsDescended": {
      "value": 10
    }
  },
  "calories": {
    "burnedResting": 1500,
    "burnedActive": 700,
    "burnedTotal": 2200
  },
  "heartRate": {
    "minValue": 45,
    "maxValue": 175,
    "restingValue": 50
  },
  "intensityMinutes": {
    "goal": 150,
    "moderate": 20,
    "vigorous": 45
  },
  "respiration": {
    "avgValue": 15,
    "minValue": 9,
    "maxValue": 30
  },
  "stress": {
    "avgLevel": 28,
    "maxLevel": 90,
    "qualifier": "calm",
    "restProportion": 0.7,
    "lowStressProportion": 0.084,
    "mediumStressProportion": 0.02,
    "highStressProportion": 0.006,
    "activityProportion": 0.15,
    "uncategorizedProportion": 0.04
  },
  "bodyBattery": {
    "minValue": 20,
    "maxValue": 95,
    "chargedValue": 60,
    "drainedValue": 70,
    "latestValue": 25,
    "endOfDayDynamicFeedbackEvent": {
      "feedbackShortType": "SHORT",
      "feedbackLongType": "SLEEP_TIME_PASSED"
    },
    "activityEvents": [
      {
        "eventType": "SLEEP",
        "bodyBatteryImpact": 46,
        "deviceId": 3001
      }
    ]
  }
}`

const hrvJSON = `{
  "calendarDate": "2026-12-03",
  "weeklyAvg": 48,
  "lastNightAvg": 51,
  "lastNight5MinHigh": 70,
  "baseline": {
    "lowUpper": 40,
    "balancedLow": 44,
    "balancedUpper": 55,
    "markerValue": 0.5
  },
  "status": "BALANCED",
  "feedbackPhrase": "HRV_BALANCED_1",
  "createTimeStamp": "2026-12-03T05:00:00.0"
}`

const vo2maxJSON = `{
  "generic": {
    "calendarDate": "2026-12-03",
    "vo2MaxPreciseValue": 47.4,
    "vo2MaxValue": 47.0,
    "sport": "RUNNING",
    "subSport": "GENERIC"
  },
  "cycling": null
}`

const vo2maxCyclingJSON = `{
  "generic": {
    "calendarDate": "2026-12-04",
    "vo2MaxPreciseValue": 47.6,
    "vo2MaxValue": 48.0,
    "sport": "RUNNING",
    "subSport": "GENERIC"
  },
  "cycling": {
    "vo2MaxPreciseValue": 44.2,
    "vo2MaxValue": 44.0
  }
}`

// breakDatabase drops every table of database, so each query fails with the
// database's own "no such table" error.
func breakDatabase(t *testing.T, database *db.DB) {
	t.Helper()
	rows, err := database.SQL().QueryContext(t.Context(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close rows: %v", err)
	}
	if _, err := database.SQL().ExecContext(t.Context(), "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("foreign keys off: %v", err)
	}
	for _, table := range tables {
		if _, err := database.SQL().ExecContext(t.Context(), "DROP TABLE "+table); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
}

// failSeries makes Garmin's Series fail with a server error for the given runs.
func (fake *fakeGarmin) failSeries(ids ...int64) {
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == mSeries && slices.Contains(ids, made.ID) {
			return errors.New("HTTP 500")
		}
		return nil
	})
}

// giveUpSplits records failures for run id's splits until the sync gives up
// on them.
func giveUpSplits(t *testing.T, database *db.DB, id int64) {
	t.Helper()
	for {
		attempts, err := garminsync.RecordFailure(t.Context(), database, garminsync.SplitsItem(id), "HTTP 500")
		if err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
		if attempts >= garminsync.MaxAttempts {
			return
		}
	}
}

// wantDatabaseErrors runs each call of calls against a broken database and
// checks it hands back the database's own error instead of hiding it or
// failing some other way.
func wantDatabaseErrors(t *testing.T, calls func(ctx context.Context, database *db.DB) map[string]func() error) {
	t.Helper()
	database := openStore(t)
	breakDatabase(t, database)
	for name, call := range calls(t.Context(), database) {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}
