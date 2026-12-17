package health_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// base is a fixed time for the fetch tests; stubGarmin ignores the range.
var base = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// stubGarmin answers the health requests with fixed lists, or with err when
// it is set. Activity requests are not used by health and panic through the
// nil embedded interface.
type stubGarmin struct {
	garminconnector.Garmin
	dailies []garminconnect.DailySummary
	sleep   []garminconnect.Sleep
	hrv     []garminconnect.HRVSummary
	vo2Max  []garminconnect.VO2MaxDay
	err     error
}

func (stub stubGarmin) Dailies(context.Context, time.Time, time.Time) ([]garminconnect.DailySummary, error) {
	return stub.dailies, stub.err
}

func (stub stubGarmin) Sleep(context.Context, time.Time, time.Time) ([]garminconnect.Sleep, error) {
	return stub.sleep, stub.err
}

func (stub stubGarmin) HRV(context.Context, time.Time, time.Time) ([]garminconnect.HRVSummary, error) {
	return stub.hrv, stub.err
}

func (stub stubGarmin) VO2Max(context.Context, time.Time, time.Time) ([]garminconnect.VO2MaxDay, error) {
	return stub.vo2Max, stub.err
}

// viaLibrary returns a library client that answers every request with body
// without touching the network, so test lists are decoded exactly as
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
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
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

// toolResult is one tool call as the model would see it, before the chat
// runner's size cut: the JSON body, or the error code and message.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
}

// testTools runs the health tools by name.
type testTools map[string]llmtools.Tool

// newTools opens an empty database and returns the health tools over it, in
// testZone.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone()}, Now: time.Now}
	tools := testTools{}
	for _, tool := range health.BuildTools(env, nil, nil) {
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

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location {
	return time.FixedZone("test", 2*3600)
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

// at is a local time in testZone.
func at(day, clock string) time.Time {
	moment, err := time.ParseInLocation(time.DateTime, day+" "+clock, testZone())
	if err != nil {
		panic(err)
	}
	return moment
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
