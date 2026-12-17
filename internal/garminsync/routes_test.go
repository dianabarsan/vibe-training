package garminsync_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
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

// call runs the handler of route ("METHOD /path" as in Routes) with body.
func (fixture routeFixture) call(t *testing.T, route, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler, ok := fixture.feature.Routes()[route]
	if !ok {
		t.Fatalf("no route %q", route)
	}
	method, path, _ := strings.Cut(route, " ")
	mux := http.NewServeMux()
	mux.HandleFunc(route, handler)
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
		"GET /api/data/health-count",
		"GET /api/data/sync-status",
		"POST /api/data/fetch-year",
		"POST /api/data/sync",
		"POST /api/data/sync/stop",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestSyncStatusBodyJSON(t *testing.T) {
	status := garminsync.Status{
		State:        garminsync.StateThrottled,
		RetryAt:      time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		LastSyncAt:   time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC),
		SkippedItems: 2,
		Unavailable:  []string{"hrv"},
	}

	body, err := json.Marshal(garminsync.SyncStatusBody(status, "2025-12-01"))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	sorted, _ := json.Marshal(got) // map keys marshal sorted
	want := `{"historyFrom":"2025-12-01","lastSyncAt":"2026-12-04T09:00:00Z","retryAt":"2026-12-04T10:00:00Z",` +
		`"skippedItems":2,"state":"throttled","unavailable":["hrv"]}`
	if string(sorted) != want {
		t.Errorf("body\n got %s\nwant %s", sorted, want)
	}
}

func TestSyncStatusZeroTimesAndNilsAreNullOrEmpty(t *testing.T) {
	body, err := json.Marshal(garminsync.SyncStatusBody(garminsync.Status{State: garminsync.StateIdle}, ""))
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
}

func TestSyncStatus(t *testing.T) {
	fixture := newRouteFixture(t)
	extended := garminsync.Progress{
		// History starts at the backfill day, even when the oldest year holds
		// no activities (an extension into a year without runs).
		BackfillFrom:     "2024-12-04",
		ActivitiesDoneTo: "2026-12-04",
		HealthDoneTo:     "2026-12-04",
		LastSyncAt:       time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	}
	if err := garminsync.SetProgress(t.Context(), fixture.database, extended); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}

	rec := fixture.call(t, "GET /api/data/sync-status", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	keys := slices.Sorted(maps.Keys(got))
	if want := []string{"historyFrom", "lastSyncAt", "retryAt", "skippedItems", "state", "unavailable"}; !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want only the sync's %v", keys, want)
	}
	if got["state"] != garminsync.StateIdle || got["historyFrom"] != "2024-12-04" || got["retryAt"] != nil {
		t.Errorf("sync status = %v", got)
	}
	if trigger := fixture.worker.PendingTrigger(); trigger != "" {
		t.Errorf("sync-status asked for a sync (%q)", trigger)
	}
}

func TestSyncStatusError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)

	rec := fixture.call(t, "GET /api/data/sync-status", "")

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("got %d %s, want 500 without the database's words", rec.Code, rec.Body)
	}
}

func TestHealthCount(t *testing.T) {
	fixture := newRouteFixture(t)
	if got := strings.TrimSpace(fixture.call(t, "GET /api/data/health-count", "").Body.String()); got != `{"health":{}}` {
		t.Errorf("empty store body = %s", got)
	}
	for _, day := range []string{"2026-12-02", "2026-12-03"} {
		if err := health.UpsertDay(t.Context(), fixture.database, health.TypeSleep, day, []byte(`{}`)); err != nil {
			t.Fatalf("UpsertHealthDay: %v", err)
		}
	}

	rec := fixture.call(t, "GET /api/data/health-count", "")

	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"health":{"sleep":2}}` {
		t.Errorf("got %d %s", rec.Code, got)
	}
}

func TestHealthCountError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/health-count", "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("got %d %s, want 500 without the database's words", rec.Code, rec.Body)
	}
}

func TestDataSyncPassesTrigger(t *testing.T) {
	for _, trigger := range []string{"app_open", "timer", "refresh", "new_chat"} {
		t.Run(trigger, func(t *testing.T) {
			fixture := newRouteFixture(t)

			rec := fixture.call(t, "POST /api/data/sync", `{"trigger":"`+trigger+`"}`)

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

			rec := fixture.call(t, "POST /api/data/sync", test.body)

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

	rec := fixture.call(t, "POST /api/data/sync/stop", "")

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

	rec := fixture.call(t, "POST /api/data/fetch-year", "")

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
