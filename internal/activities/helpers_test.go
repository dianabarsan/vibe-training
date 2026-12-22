package activities_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"

	// Europe/Bucharest without system zone files
	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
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
		t.Fatalf("Upsert(%d): %v", activity.ID, err)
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
	ids, err := activities.GetRunsNeedingSplits(t.Context(), database, 10)
	if err != nil {
		t.Fatalf("GetRunsNeedingSplits: %v", err)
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

// ownerValues are the person-name values in the fixtures; none may reach the model.
var ownerValues = []string{"Ana Runner", "ana_runner", "profile.png"}

// toolResult is one tool call as the model would see it, before the chat
// runner's size cut: the JSON body, or the error code and message.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
}

// testTools runs the activities tools by name.
type testTools map[string]llmtools.Tool

// newTools opens an empty database and returns the activities tools over it, in
// testZone.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone()}, Now: time.Now}
	tools := testTools{}
	for _, tool := range activities.BuildTools(env, nil, nil) {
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

// addActivity stores an activity with the given ids, type, start and raw JSON.
func addActivity(t *testing.T, database *db.DB, activity activities.Activity, raw string) {
	t.Helper()
	activity.Day = activity.StartLocal.Format(time.DateOnly)
	activity.Raw = json.RawMessage(raw)
	if _, err := activities.Upsert(t.Context(), database, activity); err != nil {
		t.Fatalf("Upsert %d: %v", activity.ID, err)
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

// listed returns the activities list in a decoded list_activities result.
func listed(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	list, ok := body["activities"].([]any)
	if !ok {
		t.Fatalf("result has no activities list: %v", body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// activityOf returns the activity object of a get_activity result.
func activityOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	found, ok := body["activity"].(map[string]any)
	if !ok {
		t.Fatalf("result has no activity object: %v", body)
	}
	return found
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

// wantNoPrivateData checks that content holds no owner name and no GPS.
func wantNoPrivateData(t *testing.T, content string) {
	t.Helper()
	lower := strings.ToLower(content)
	for _, banned := range append(slices.Clone(ownerValues), "owner", "latitude", "longitude", gpsLatitude, gpsLongitude) {
		if strings.Contains(lower, strings.ToLower(banned)) {
			t.Errorf("result contains %q:\n%s", banned, content)
		}
	}
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) {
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

const (
	gpsLatitude  = "44.43215"
	gpsLongitude = "26.10531"
)

// ownerAndGPS are the person-name, GPS and bookkeeping fields every Garmin
// activity carries.
const ownerAndGPS = `"ownerId": 999,
  "ownerDisplayName": "ana_runner",
  "ownerFullName": "Ana Runner",
  "ownerProfileImageUrlSmall": "https://example.com/s/profile.png",
  "ownerProfileImageUrlMedium": "https://example.com/m/profile.png",
  "ownerProfileImageUrlLarge": "https://example.com/l/profile.png",
  "startLatitude": ` + gpsLatitude + `,
  "startLongitude": ` + gpsLongitude + `,
  "endLatitude": ` + gpsLatitude + `,
  "endLongitude": ` + gpsLongitude + `,
  "eventType": {
    "typeId": 9,
    "typeKey": "uncategorized"
  },
  "privacy": {
    "typeId": 4,
    "typeKey": "groups"
  },
  "activityUUID": "0b7c",
  "beginTimestamp": 1764745200000,
  "startTimeGMT": "2026-12-03 07:00:00",
  "sportTypeId": 1,
  "manufacturer": "GARMIN",
  "isFavorite": false,
  "favorite": false,
  "hasImages": false,
  "hasVideo": false,
  "isParent": false,
  "parent": false,
  "autoCalcCalories": false,
  "isAutoCalcCalories": false,
  "elevationCorrected": false,
  "isElevationCorrected": false,
  "decoDive": false,
  "isDecoDive": false,
  "summarizedDiveInfo": {
    "summarizedDiveGases": []
  },
  "qualifyingDive": false,
  "manualActivity": false,
  "isManualActivity": false,
  "pr": false,
  "isPR": false,
  "waterEstimated": 700.0,
  "packWeightCalories": 0,
  "minActivityLapDuration": 1.5,
  "userProfileId": 999,
  "deviceId": 3001,
  "timeZoneId": 124`

// runJSON is a run started 2026-12-03 09:00 local (07:00 UTC).
func runJSON(id int64, typeKey string) string {
	return fmt.Sprintf(
		`{
  "activityId": %d,
  "activityName": "Morning Run",
  "startTimeLocal": "2026-12-03 09:00:00",
  "activityType": {
    "typeId": 1,
    "typeKey": %q,
    "parentTypeId": 17
  },
  %s,
  "endTimeGMT": "2026-12-03 07:51:40",
  "locationName": "Riverside",
  "distance": 10123.4,
  "duration": 3005.6,
  "elapsedDuration": 3100.2,
  "movingDuration": 2990.1,
  "averageSpeed": 2.9,
  "avgGradeAdjustedSpeed": 3.0,
  "maxSpeed": 4.0,
  "averageHR": 151.6,
  "maxHR": 172.0,
  "hrTimeInZone_1": 60.0,
  "hrTimeInZone_2": 600.0,
  "hrTimeInZone_3": 1500.0,
  "hrTimeInZone_4": 800.0,
  "hrTimeInZone_5": 45.4,
  "aerobicTrainingEffect": 3.299999952316284,
  "anaerobicTrainingEffect": 0.5,
  "trainingEffectLabel": "AEROBIC_BASE",
  "activityTrainingLoad": 87.53,
  "aerobicTrainingEffectMessage": "IMPROVING_AEROBIC_BASE_8",
  "anaerobicTrainingEffectMessage": "NO_ANAEROBIC_BENEFIT_0",
  "averageRunningCadenceInStepsPerMinute": 168.4,
  "maxRunningCadenceInStepsPerMinute": 180.0,
  "avgStrideLength": 90.38,
  "avgGroundContactTime": 251.7,
  "avgVerticalOscillation": 8.01,
  "avgVerticalRatio": 8.87,
  "avgPower": 250.0,
  "maxPower": 400.0,
  "normPower": 260.0,
  "powerTimeInZone_1": 10.0,
  "powerTimeInZone_2": 20.0,
  "powerTimeInZone_3": 30.0,
  "powerTimeInZone_4": 40.0,
  "powerTimeInZone_5": 50.0,
  "fastestSplit_1000": 300.4,
  "fastestSplit_1609": 500.0,
  "fastestSplit_5000": 1600.0,
  "elevationGain": 45.0,
  "elevationLoss": 44.0,
  "minElevation": 80.2,
  "maxElevation": 120.8,
  "calories": 650.0,
  "differenceBodyBattery": -12,
  "avgRespirationRate": 33.2,
  "minRespirationRate": 20.1,
  "maxRespirationRate": 45.3,
  "moderateIntensityMinutes": 10,
  "vigorousIntensityMinutes": 40,
  "minTemperature": 2.0,
  "maxTemperature": 9.0,
  "lapCount": 10,
  "steps": 9000,
  "splitSummaries": [
    {
      "noOfSplits": 3,
      "duration": 2700.0,
      "splitType": "RWD_RUN",
      "distance": 9500.0,
      "averageSpeed": 3.5
    },
    {
      "noOfSplits": 2,
      "duration": 300.0,
      "splitType": "RWD_WALK",
      "distance": 600.0,
      "averageSpeed": 2.0
    },
    {
      "noOfSplits": 1,
      "duration": 3005.6,
      "splitType": "INTERVAL_ACTIVE",
      "distance": 10123.4,
      "averageSpeed": 2.9
    }
  ]
}`,
		id,
		typeKey,
		ownerAndGPS,
	)
}

// strengthJSON is a strength session; weights in grams, set durations in ms.
const strengthJSON = `{
  "activityId": 201,
  "activityName": "Legs",
  "startTimeLocal": "2026-12-04 18:00:00",
  "activityType": {
    "typeId": 13,
    "typeKey": "strength_training",
    "parentTypeId": 29
  },
  ` + ownerAndGPS + `,
  "endTimeGMT": "2026-12-04 16:45:00",
  "duration": 2700.0,
  "averageHR": 110.2,
  "maxHR": 150.0,
  "hrTimeInZone_1": 900.0,
  "hrTimeInZone_2": 900.0,
  "hrTimeInZone_3": 600.0,
  "hrTimeInZone_4": 300.0,
  "hrTimeInZone_5": 0.0,
  "totalSets": 8,
  "activeSets": 8,
  "totalReps": 77,
  "aerobicTrainingEffect": 1.8,
  "anaerobicTrainingEffect": 0.4,
  "trainingEffectLabel": "RECOVERY",
  "activityTrainingLoad": 20.0,
  "aerobicTrainingEffectMessage": "RECOVERY_5",
  "anaerobicTrainingEffectMessage": "NO_ANAEROBIC_BENEFIT_0",
  "calories": 250.0,
  "differenceBodyBattery": -5,
  "avgElevation": -500.0,
  "splitSummaries": [],
  "summarizedExerciseSets": [
    {
      "category": "CALF_RAISE",
      "reps": 58,
      "volume": 520000,
      "duration": 220628.0,
      "sets": 2,
      "maxWeight": 20000
    },
    {
      "category": "CALF_RAISE",
      "subCategory": "SINGLE_LEG_STANDING_DUMBBELL_CALF_RAISE",
      "reps": 19,
      "volume": 0,
      "duration": 61000.0,
      "sets": 6,
      "maxWeight": 0
    }
  ]
}`

// mobilityJSON is a mobility session, which takes the default rule.
const mobilityJSON = `{
  "activityId": 301,
  "activityName": "Stretch",
  "startTimeLocal": "2026-12-05 07:30:00",
  "activityType": {
    "typeId": 266,
    "typeKey": "mobility",
    "parentTypeId": 29
  },
  ` + ownerAndGPS + `,
  "endTimeGMT": "2026-12-05 05:55:00",
  "distance": 1500.0,
  "duration": 1500.4,
  "movingDuration": 1400.0,
  "averageSpeed": 1.0,
  "maxVerticalSpeed": 0.4,
  "averageHR": 90.0,
  "maxHR": 101.0,
  "hrTimeInZone_1": 125.0,
  "fastestSplit_1000": 400.0,
  "calories": 80.0,
  "avgElevation": -500.0,
  "maxElevation": null,
  "locationName": "Home",
  "activeLengths": 0,
  "lapCount": 1,
  "poolLength": 2500.0,
  "splitSummaries": [],
  "summarizedExerciseSets": [
    {
      "category": "UNKNOWN",
      "reps": 7,
      "volume": 0,
      "duration": 1550782.9,
      "sets": 1,
      "maxWeight": 0
    }
  ],
  "nested": {
    "poolLengthInMeters": 25.0,
    "deviceId": 7,
    "endLatitude": 1.5
  }
}`

// bareRunJSON is an old run with almost nothing recorded.
const bareRunJSON = `{
  "activityId": 401,
  "activityName": "Old run",
  "startTimeLocal": "2015-03-01 10:00:00",
  "activityType": {
    "typeId": 1,
    "typeKey": "running"
  },
  "locationName": null,
  "distance": null
}`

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
