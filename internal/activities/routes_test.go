package activities_test

import (
	"encoding/json"
	"fmt"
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
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// routeFixture is the activities feature over a fresh database.
type routeFixture struct {
	feature  *activities.Feature
	database *db.DB
}

func newRouteFixture(t *testing.T) routeFixture {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: time.UTC}, Now: time.Now}
	return routeFixture{feature: activities.Start(env, nil, nil), database: database}
}

// call runs the handler of route ("METHOD /path" as in Routes) for a request
// to path; an empty path is the route's own.
func (fixture routeFixture) call(t *testing.T, route, path string) *httptest.ResponseRecorder {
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
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, path, http.NoBody))
	return recorder
}

func closeNow(t *testing.T, database *db.DB) {
	t.Helper()
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestActivityRoutes(t *testing.T) {
	got := slices.Sorted(maps.Keys(newRouteFixture(t).feature.Routes()))
	want := []string{
		"GET /api/data/activities",
		"GET /api/data/activities/{id}/splits",
		"GET /api/data/activity-count",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestActivityCount(t *testing.T) {
	fixture := newRouteFixture(t)
	if got := strings.TrimSpace(fixture.call(t, "GET /api/data/activity-count", "").Body.String()); got != `{"counts":{},"splits":{"done":0,"total":0}}` {
		t.Errorf("empty store body = %s", got)
	}
	mustUpsert(t, fixture.database, run(1, "2026-12-02"))
	mustUpsert(t, fixture.database, run(2, "2026-12-03"))
	if err := activities.ReplaceSplits(t.Context(), fixture.database, 1, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}

	rec := fixture.call(t, "GET /api/data/activity-count", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"counts":{"running":2},"splits":{"done":1,"total":2}}` {
		t.Errorf("body = %s", got)
	}
}

func TestActivityCountError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/activity-count", "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("got %d %s, want 500 without the database's words", rec.Code, rec.Body)
	}
}

func TestDataActivities(t *testing.T) {
	fixture := newRouteFixture(t)
	activity := run(7, "2026-12-03")
	activity.Name = "Morning"
	activity.DistanceM = 5000.5
	activity.DurationS = 1500
	mustUpsert(t, fixture.database, activity)

	rec := fixture.call(t, "GET /api/data/activities", "")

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

	rec := fixture.call(t, "GET /api/data/activities", "")

	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	if len(got) != 20 {
		t.Errorf("activities = %d, want 20", len(got))
	}
}

func TestDataActivitiesEmptyIsArray(t *testing.T) {
	rec := newRouteFixture(t).call(t, "GET /api/data/activities", "")
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("body = %s, want []", got)
	}
}

func TestDataActivitiesError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/activities", "")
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

	rec := fixture.call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/42/splits")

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
	rec := newRouteFixture(t).call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/999/splits")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("got %d %s, want 200 []", rec.Code, rec.Body)
	}
}

func TestDataSplitsBadID(t *testing.T) {
	for _, id := range []string{"abc", "1.5", "-", "99999999999999999999"} {
		t.Run(id, func(t *testing.T) {
			rec := newRouteFixture(t).call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/"+id+"/splits")
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestDataSplitsError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/activities/{id}/splits", "/api/data/activities/1/splits")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}
