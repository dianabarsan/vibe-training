package activities_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"

	// Europe/Bucharest without system zone files
	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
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

func (fake *fakeGarmin) setHook(hook func(ctx context.Context, made call) error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hook = hook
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

// activityJSON is a in Garmin's activity list format, starting at 07:00 local
// time in UTC+2.
func activityJSON(activity fakeActivity) string {
	return fmt.Sprintf(
		`{
  "activityId": %d,
  "activityName": "Activity %d",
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
		t.Fatalf("UpsertActivity(%d): %v", activity.ID, err)
	}
	return changed
}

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

// threeRunsAndStrength stores runs 1-3 on 1, 3 and 2 December and a strength
// session (4) on 4 December.
func threeRunsAndStrength(t *testing.T) *db.DB {
	t.Helper()
	database := openStore(t)
	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-12-03"))
	mustUpsert(t, database, run(3, "2026-12-02"))
	strength := run(4, "2026-12-04")
	strength.TypeKey = "strength_training"
	mustUpsert(t, database, strength)
	return database
}

// runsNeedingSplits returns up to 10 runs needing splits.
func runsNeedingSplits(t *testing.T, database *db.DB) []int64 {
	t.Helper()
	ids, err := activities.RunsNeedingSplits(t.Context(), database, 10)
	if err != nil {
		t.Fatalf("RunsNeedingSplits: %v", err)
	}
	return ids
}

var testSplits = []activities.Split{
	{Index: 0, DistanceM: 1000, DurationS: 300, AvgHR: 140, ElevGainM: sql.Null[float64]{V: 12.5, Valid: true}},
	{Index: 1, DistanceM: 1000, DurationS: 295, AvgHR: 150, ElevGainM: sql.Null[float64]{Valid: true}},
	{Index: 2, DistanceM: 400, DurationS: 130, AvgHR: 155, Partial: true},
}

// The activities tests never ask for health data.

func (*fakeGarmin) Dailies(context.Context, time.Time, time.Time) ([]garminconnect.DailySummary, error) {
	return nil, nil
}

func (*fakeGarmin) Sleep(context.Context, time.Time, time.Time) ([]garminconnect.Sleep, error) {
	return nil, nil
}

func (*fakeGarmin) HRV(context.Context, time.Time, time.Time) ([]garminconnect.HRVSummary, error) {
	return nil, nil
}

func (*fakeGarmin) VO2Max(context.Context, time.Time, time.Time) ([]garminconnect.VO2MaxDay, error) {
	return nil, nil
}
