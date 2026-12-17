package garminsync_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

const testGarminKey = "super-secret-garmin-key"

// routeFixture is a feature over a fresh database whose worker has a fake
// Garmin but is not running: a sync asked for stays pending.
type routeFixture struct {
	feature  *garminsync.Feature
	worker   *garminsync.Worker
	database *db.DB
}

func newRouteFixture(t *testing.T) routeFixture {
	t.Helper()
	database := openStore(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := garminsync.New(database, newFakeGarmin(t), time.UTC, log, time.Now)
	return routeFixture{
		feature:  garminsync.NewTestFeature(worker, database),
		worker:   worker,
		database: database,
	}
}

// call runs the handler of route ("METHOD /path" as in Routes) for a request
// to path with body; an empty path is the route's own.
func (fixture routeFixture) call(t *testing.T, route, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler, ok := fixture.feature.Routes()[route]
	if !ok {
		t.Fatalf("no route %q", route)
	}
	method, pattern, _ := strings.Cut(route, " ")
	if path == "" {
		path = pattern
	}
	mux := http.NewServeMux()
	mux.HandleFunc(route, handler) // fills request.PathValue
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func closeNow(t *testing.T, database *db.DB) {
	t.Helper()
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDataRoutes(t *testing.T) {
	got := slices.Sorted(maps.Keys(newRouteFixture(t).feature.Routes()))
	want := []string{
		"GET /api/data/activities",
		"GET /api/data/activities/{id}/splits",
		"GET /api/data/status",
		"POST /api/data/fetch-year",
		"POST /api/data/sync",
		"POST /api/data/sync/stop",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestStatusBodyJSON(t *testing.T) {
	status := garminsync.Status{
		State:        garminsync.StateThrottled,
		RetryAt:      time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		LastSyncAt:   time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC),
		SkippedItems: 2,
		Unavailable:  []string{"hrv"},
	}
	summary := garminsync.DataSummary{
		Counts:      map[string]int{"running": 3},
		Health:      map[string]int{"sleep": 5},
		SplitsDone:  1,
		SplitsTotal: 3,
		HistoryFrom: "2025-12-01",
	}

	body, err := json.Marshal(garminsync.StatusBody(status, summary))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	sorted, _ := json.Marshal(got) // map keys marshal sorted
	want := `{"counts":{"running":3},"health":{"sleep":5},"historyFrom":"2025-12-01",` +
		`"lastSyncAt":"2026-12-04T09:00:00Z","retryAt":"2026-12-04T10:00:00Z",` +
		`"skippedItems":2,"splits":{"done":1,"total":3},"state":"throttled","unavailable":["hrv"]}`
	if string(sorted) != want {
		t.Errorf("body\n got %s\nwant %s", sorted, want)
	}
}

func TestStatusBodyZeroTimesAndNilsAreNullOrEmpty(t *testing.T) {
	body, err := json.Marshal(garminsync.StatusBody(garminsync.Status{State: garminsync.StateIdle}, garminsync.DataSummary{}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, key := range []string{"retryAt", "lastSyncAt"} {
		if value, ok := got[key]; !ok || value != nil {
			t.Errorf("%s = %v (present %v), want null", key, value, ok)
		}
	}
	if list, ok := got["unavailable"].([]any); !ok || len(list) != 0 {
		t.Errorf("unavailable = %#v, want []", got["unavailable"])
	}
	for _, key := range []string{"counts", "health"} {
		if object, ok := got[key].(map[string]any); !ok || len(object) != 0 {
			t.Errorf("%s = %#v, want {}", key, got[key])
		}
	}
}

func TestDataStatusReadsDatabaseAndStartsNoSync(t *testing.T) {
	fixture := newRouteFixture(t)
	ctx := t.Context()
	mustUpsert(t, fixture.database, run(5, "2026-12-03"))
	extended := garminsync.Progress{
		// History starts at the backfill day, even when the oldest year holds
		// no activities (an extension into a year without runs).
		BackfillFrom:     "2024-12-04",
		ActivitiesDoneTo: "2026-12-04",
		HealthDoneTo:     "2026-12-04",
		LastSyncAt:       time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	}
	if err := garminsync.SetProgress(ctx, fixture.database, extended); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}
	if err := activities.ReplaceSplits(ctx, fixture.database, 5, []activities.Split{{Index: 1, DistanceM: 1000, DurationS: 300}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := garminsync.UpsertHealthDay(ctx, fixture.database, garminsync.KindSleep, "2026-12-03", []byte(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}

	rec := fixture.call(t, "GET /api/data/status", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got struct {
		State       string         `json:"state"`
		Counts      map[string]int `json:"counts"`
		Health      map[string]int `json:"health"`
		Splits      struct{ Done, Total int }
		HistoryFrom string `json:"historyFrom"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	if got.State != garminsync.StateIdle || got.Counts["running"] != 1 || got.Health["sleep"] != 1 ||
		got.Splits.Done != 1 || got.Splits.Total != 1 || got.HistoryFrom != "2024-12-04" {
		t.Errorf("status = %+v", got)
	}
	if trigger := fixture.worker.PendingTrigger(); trigger != "" {
		t.Errorf("status asked for a sync (%q)", trigger)
	}
}

func TestDataStatusSummaryError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)

	rec := fixture.call(t, "GET /api/data/status", "", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("body leaks internals: %s", rec.Body)
	}
}

func TestDataSyncPassesTrigger(t *testing.T) {
	for _, trigger := range []string{"app_open", "timer", "refresh", "new_chat"} {
		t.Run(trigger, func(t *testing.T) {
			fixture := newRouteFixture(t)

			rec := fixture.call(t, "POST /api/data/sync", "", `{"trigger":"`+trigger+`"}`)

			if rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
			if got := fixture.worker.PendingTrigger(); got != trigger {
				t.Errorf("pending trigger = %q, want %q", got, trigger)
			}
		})
	}
}

func TestDataSyncRejectsBadTrigger(t *testing.T) {
	for _, test := range []struct{ name, body string }{
		{"missing body", ""},
		{"malformed JSON", "{"},
		{"empty trigger", `{"trigger":""}`},
		{"server-only server_start", `{"trigger":"server_start"}`},
		{"server-only fetch_year", `{"trigger":"fetch_year"}`},
		{"unknown trigger", `{"trigger":"bogus"}`},
		{"oversized body", `{"trigger":"` + strings.Repeat("a", 2000) + `"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRouteFixture(t)

			rec := fixture.call(t, "POST /api/data/sync", "", test.body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if got := fixture.worker.PendingTrigger(); got != "" {
				t.Errorf("pending trigger = %q, want none", got)
			}
		})
	}
}

// Stop and FetchAnotherYear themselves are tested in worker_test.go; these
// check the routes call them and answer.
func TestDataSyncStop(t *testing.T) {
	fixture := newRouteFixture(t)
	stopped := fixture.worker.PretendSyncing(t)

	rec := fixture.call(t, "POST /api/data/sync/stop", "", "")

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	if !stopped() {
		t.Error("the running sync was not stopped")
	}
}

func TestDataFetchYear(t *testing.T) {
	fixture := newRouteFixture(t)
	synced := garminsync.Progress{
		BackfillFrom:     "2025-12-04",
		ActivitiesDoneTo: "2026-12-04",
		HealthDoneTo:     "2026-12-04",
		LastSyncAt:       time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	}
	if err := garminsync.SetProgress(t.Context(), fixture.database, synced); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}

	rec := fixture.call(t, "POST /api/data/fetch-year", "", "")

	if rec.Code != http.StatusAccepted {
		t.Errorf("status = %d, want 202", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", rec.Body)
	}
	if got := fixture.worker.PendingTrigger(); got != garminsync.TriggerFetchYear {
		t.Errorf("pending trigger = %q, want %q", got, garminsync.TriggerFetchYear)
	}
}

func TestDataActivities(t *testing.T) {
	fixture := newRouteFixture(t)
	activity := run(7, "2026-12-03")
	activity.Name = "Morning"
	activity.DistanceM = 5000.5
	activity.DurationS = 1500
	mustUpsert(t, fixture.database, activity)

	rec := fixture.call(t, "GET /api/data/activities", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"id":7,"day":"2026-12-03","type":"running","name":"Morning","distanceM":5000.5,"durationS":1500}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

func TestDataActivitiesAtMostTwenty(t *testing.T) {
	fixture := newRouteFixture(t)
	for id := range int64(21) {
		mustUpsert(t, fixture.database, run(id+1, fmt.Sprintf("2026-11-%02d", id+1)))
	}

	rec := fixture.call(t, "GET /api/data/activities", "", "")

	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	if len(got) != 20 {
		t.Errorf("activities = %d, want 20", len(got))
	}
}

func TestDataActivitiesEmptyIsArray(t *testing.T) {
	rec := newRouteFixture(t).call(t, "GET /api/data/activities", "", "")
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("body = %s, want []", got)
	}
}

func TestDataActivitiesError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/activities", "", "")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataSplits(t *testing.T) {
	fixture := newRouteFixture(t)
	mustUpsert(t, fixture.database, run(42, "2026-12-03"))
	splits := []activities.Split{
		{Index: 1, DistanceM: 1000, DurationS: 300, AvgHR: 150.5},
		{Index: 2, DistanceM: 400, DurationS: 120, AvgHR: 155, Partial: true},
	}
	if err := activities.ReplaceSplits(t.Context(), fixture.database, 42, splits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}

	rec := fixture.call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/42/splits", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"index":1,"distanceM":1000,"durationS":300,"avgHR":150.5,"partial":false},` +
		`{"index":2,"distanceM":400,"durationS":120,"avgHR":155,"partial":true}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

func TestDataSplitsUnknownActivityIsEmptyList(t *testing.T) {
	rec := newRouteFixture(t).call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/999/splits", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("got %d %s, want 200 []", rec.Code, rec.Body)
	}
}

func TestDataSplitsBadID(t *testing.T) {
	for _, id := range []string{"abc", "1.5", "-", "99999999999999999999"} {
		t.Run(id, func(t *testing.T) {
			rec := newRouteFixture(t).call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/"+id+"/splits", "")
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestDataSplitsError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/1/splits", "")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataResponsesNeverContainGarminKey(t *testing.T) {
	fixture := newRouteFixture(t)
	mustUpsert(t, fixture.database, run(1, "2026-12-03"))
	for route, handler := range fixture.feature.Routes() {
		method, pattern, _ := strings.Cut(route, " ")
		path := strings.Replace(pattern, "{id}", "1", 1)
		recorder := httptest.NewRecorder()
		mux := http.NewServeMux()
		mux.HandleFunc(route, handler)
		mux.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(`{"trigger":"timer"}`)))
		if strings.Contains(recorder.Body.String(), testGarminKey) {
			t.Errorf("%s leaks the key", route)
		}
	}
}

func TestStartWithoutGarminIsNotConnected(t *testing.T) {
	env := llmtools.Env{DB: openStore(t), Config: config.Config{Location: time.UTC}, Now: time.Now}

	feature := garminsync.Start(env, nil, nil)
	state := feature.Status(t.Context()).State
	feature.Shutdown()

	if state != garminsync.StateNotConnected {
		t.Errorf("state = %q, want %q", state, garminsync.StateNotConnected)
	}
}
