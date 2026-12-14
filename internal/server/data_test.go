package server_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/server"
)

const testGarminKey = "super-secret-garmin-key"

func TestDataRoutesNeedLogin(t *testing.T) {
	handler, _ := dataServer(t, &fakeData{})
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/data/status"},
		{"GET", "/api/data/activities"},
		{"GET", "/api/data/activities/1/splits"},
		{"POST", "/api/data/sync"},
		{"POST", "/api/data/sync/stop"},
		{"POST", "/api/data/fetch-year"},
	} {
		rec := do(handler, dataRequest(route.method, route.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", route.method, route.path, rec.Code)
		}
	}
}

func TestDataStatusJSON(t *testing.T) {
	retry := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	fake := &fakeData{
		status: garminsync.Status{
			State:        garminsync.StateThrottled,
			RetryAt:      retry,
			LastSyncAt:   last,
			SkippedItems: 2,
			Unavailable:  []string{"hrv"},
		},
		summary: server.DataSummary{
			Counts:      map[string]int{"running": 3},
			Health:      map[string]int{"sleep": 5},
			SplitsDone:  1,
			SplitsTotal: 3,
			HistoryFrom: "2025-12-01",
		},
	}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/status", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got map[string]any
	decode(t, rec, &got)
	want := `{"counts":{"running":3},"health":{"sleep":5},"historyFrom":"2025-12-01",` +
		`"lastSyncAt":"2026-12-04T09:00:00Z","retryAt":"2026-12-04T10:00:00Z",` +
		`"skippedItems":2,"splits":{"done":1,"total":3},"state":"throttled","unavailable":["hrv"]}`
	gotJSON, _ := json.Marshal(got) // map keys marshal sorted
	if string(gotJSON) != want {
		t.Errorf("body\n got %s\nwant %s", gotJSON, want)
	}
}

func TestDataStatusStartsNoSync(t *testing.T) {
	fake := &fakeData{}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/status", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if count := fake.count("Sync"); count != 0 {
		t.Errorf("Sync calls = %d, want 0", count)
	}
}

func TestDataSyncPassesTrigger(t *testing.T) {
	for _, trigger := range []string{"app_open", "timer", "refresh", "new_chat"} {
		t.Run(trigger, func(t *testing.T) {
			fake := &fakeData{}
			handler, cookie := dataServer(t, fake)

			rec := do(handler, dataRequestWithBody("POST", "/api/data/sync", cookie, `{"trigger":"`+trigger+`"}`))

			if rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
			if got := fake.syncTriggers(); !slices.Equal(got, []string{trigger}) {
				t.Errorf("Sync triggers = %v, want [%s]", got, trigger)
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
			fake := &fakeData{}
			handler, cookie := dataServer(t, fake)

			rec := do(handler, dataRequestWithBody("POST", "/api/data/sync", cookie, test.body))

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if count := fake.count("Sync"); count != 0 {
				t.Errorf("Sync calls = %d, want 0", count)
			}
		})
	}
}

func TestDataSyncStop(t *testing.T) {
	fake := &fakeData{}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("POST", "/api/data/sync/stop", cookie))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	if fake.count("Stop") != 1 {
		t.Errorf("Stop calls = %d, want 1", fake.count("Stop"))
	}
}

func TestDataRefreshRouteGone(t *testing.T) {
	handler, cookie := dataServer(t, &fakeData{})
	rec := do(handler, dataRequest("POST", "/api/data/refresh", cookie))
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 404 or 405", rec.Code)
	}
}

func TestDataStatusZeroTimesAndNilsAreOmittedOrEmpty(t *testing.T) {
	fake := &fakeData{status: garminsync.Status{State: garminsync.StateIdle}}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/status", cookie))

	var got map[string]any
	decode(t, rec, &got)
	for _, key := range []string{"retryAt", "lastSyncAt"} {
		if value, ok := got[key]; !ok || value != nil {
			t.Errorf("%s = %v (present %v), want null", key, value, ok)
		}
	}
	for _, key := range []string{"unavailable"} {
		if value, ok := got[key].([]any); !ok || len(value) != 0 {
			t.Errorf("%s = %v, want []", key, got[key])
		}
	}
	for _, key := range []string{"counts", "health"} {
		if value, ok := got[key].(map[string]any); !ok || len(value) != 0 {
			t.Errorf("%s = %v, want {}", key, got[key])
		}
	}
}

func TestDataStatusSummaryError(t *testing.T) {
	fake := &fakeData{summaryErr: errors.New("db path /secret/place broke")}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/status", cookie))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("body leaks internals: %s", rec.Body)
	}
}

func TestDataActivities(t *testing.T) {
	fake := &fakeData{latest: []db.Activity{
		{ID: 7, Day: "2026-12-03", TypeKey: "running", Name: "Morning", DistanceM: 5000.5, DurationS: 1500},
	}}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/activities", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"id":7,"day":"2026-12-03","type":"running","name":"Morning","distanceM":5000.5,"durationS":1500}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if fake.gotLimit != 20 {
		t.Errorf("limit = %d, want 20", fake.gotLimit)
	}
}

func TestDataActivitiesEmptyIsArray(t *testing.T) {
	handler, cookie := dataServer(t, &fakeData{})
	rec := do(handler, dataRequest("GET", "/api/data/activities", cookie))
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("body = %s, want []", got)
	}
}

func TestDataActivitiesError(t *testing.T) {
	handler, cookie := dataServer(t, &fakeData{latestErr: errors.New("boom")})
	rec := do(handler, dataRequest("GET", "/api/data/activities", cookie))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataSplits(t *testing.T) {
	fake := &fakeData{splits: []db.Split{
		{Index: 1, DistanceM: 1000, DurationS: 300, AvgHR: 150.5},
		{Index: 2, DistanceM: 400, DurationS: 120, AvgHR: 155, Partial: true},
	}}
	handler, cookie := dataServer(t, fake)

	rec := do(handler, dataRequest("GET", "/api/data/activities/42/splits", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"index":1,"distanceM":1000,"durationS":300,"avgHR":150.5,"partial":false},` +
		`{"index":2,"distanceM":400,"durationS":120,"avgHR":155,"partial":true}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if fake.gotID != 42 {
		t.Errorf("id = %d, want 42", fake.gotID)
	}
}

func TestDataSplitsUnknownActivityIsEmptyList(t *testing.T) {
	handler, cookie := dataServer(t, &fakeData{})
	rec := do(handler, dataRequest("GET", "/api/data/activities/999/splits", cookie))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("got %d %s, want 200 []", rec.Code, rec.Body)
	}
}

func TestDataSplitsBadID(t *testing.T) {
	for _, id := range []string{"abc", "1.5", "-", "99999999999999999999"} {
		t.Run(id, func(t *testing.T) {
			fake := &fakeData{}
			handler, cookie := dataServer(t, fake)
			rec := do(handler, dataRequest("GET", "/api/data/activities/"+id+"/splits", cookie))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestDataSplitsError(t *testing.T) {
	handler, cookie := dataServer(t, &fakeData{splitsErr: errors.New("boom")})
	rec := do(handler, dataRequest("GET", "/api/data/activities/1/splits", cookie))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataActions(t *testing.T) {
	for _, test := range []struct{ path, method string }{
		{"/api/data/fetch-year", "FetchAnotherYear"},
	} {
		t.Run(test.method, func(t *testing.T) {
			fake := &fakeData{}
			handler, cookie := dataServer(t, fake)

			rec := do(handler, dataRequest("POST", test.path, cookie))

			if rec.Code != http.StatusAccepted {
				t.Errorf("status = %d, want 202", rec.Code)
			}
			if fake.count(test.method) != 1 {
				t.Errorf("%s calls = %d, want 1", test.method, fake.count(test.method))
			}
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want empty", rec.Body)
			}
		})
	}
}

func TestDataResponsesNeverContainGarminKey(t *testing.T) {
	fake := &fakeData{
		latest: []db.Activity{{ID: 1}},
		splits: []db.Split{{Index: 1}},
	}
	handler, cookie := dataServer(t, fake)
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/data/status"},
		{"GET", "/api/data/activities"},
		{"GET", "/api/data/activities/1/splits"},
		{"POST", "/api/data/sync"},
		{"POST", "/api/data/sync/stop"},
		{"POST", "/api/data/fetch-year"},
	} {
		rec := do(handler, dataRequest(route.method, route.path, cookie))
		if strings.Contains(rec.Body.String(), testGarminKey) {
			t.Errorf("%s %s leaks the key", route.method, route.path)
		}
	}
}

func realDataSource(t *testing.T) (server.DataSource, *db.DB) {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() }) // nothing to recover from at test end
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := garminsync.New(database, nil, &garminsync.RequestCounter{}, time.UTC, log, time.Now)
	return server.NewDataSource(worker, database), database
}

func TestDataSourceEmptyStore(t *testing.T) {
	data, _ := realDataSource(t)

	sum, err := data.Summary(t.Context())
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if sum.HistoryFrom != "" || sum.SplitsDone != 0 || sum.SplitsTotal != 0 {
		t.Errorf("summary = %+v, want empty", sum)
	}
	if got := data.Status(t.Context()).State; got != garminsync.StateNotConnected {
		t.Errorf("state = %q, want not_connected", got)
	}
	splits, err := data.Splits(t.Context(), 999)
	if err != nil || len(splits) != 0 {
		t.Errorf("Splits(unknown) = %v, %v; want empty, nil", splits, err)
	}
	// Without a Garmin key these only have to be safe to call.
	data.Sync(garminsync.TriggerAppOpen)
	data.Stop()
	data.FetchAnotherYear()
}

func TestDataSourceReadsStore(t *testing.T) {
	data, database := realDataSource(t)
	ctx := t.Context()
	start := time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC)
	run := db.Activity{
		ID:         5,
		StartLocal: start,
		Day:        "2026-12-03",
		TypeKey:    "running",
		Name:       "Morning",
		DistanceM:  5000,
		DurationS:  1500,
		Raw:        []byte(`{}`),
	}
	if _, err := database.UpsertActivity(ctx, run); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
	if err := database.SetProgress(ctx, db.Progress{BackfillFrom: "2025-12-04"}); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}
	if err := database.ReplaceSplits(ctx, 5, []db.Split{{Index: 1, DistanceM: 1000, DurationS: 300}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := database.UpsertHealthDay(ctx, "sleep", "2026-12-03", []byte(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}

	sum, err := data.Summary(ctx)
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if sum.Counts["running"] != 1 || sum.Health["sleep"] != 1 ||
		sum.SplitsDone != 1 || sum.SplitsTotal != 1 || sum.HistoryFrom != "2025-12-04" {
		t.Errorf("summary = %+v", sum)
	}
	acts, err := data.Latest(ctx, 20)
	if err != nil || len(acts) != 1 || acts[0].ID != 5 {
		t.Errorf("Latest = %v, %v", acts, err)
	}
	splits, err := data.Splits(ctx, 5)
	if err != nil || len(splits) != 1 {
		t.Errorf("Splits = %v, %v", splits, err)
	}
}

// History starts at the backfill day, even when the oldest year holds no
// activities (an extension into a year without runs).
func TestStatusHistoryFromIsBackfillDay(t *testing.T) {
	data, database := realDataSource(t)
	ctx := t.Context()
	run := db.Activity{
		ID:         5,
		StartLocal: time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC),
		Day:        "2026-12-03",
		TypeKey:    "running",
		DistanceM:  5000,
		DurationS:  1500,
		Raw:        []byte(`{}`),
	}
	if _, err := database.UpsertActivity(ctx, run); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
	extended := db.Progress{
		BackfillFrom:     "2024-12-04",
		ActivitiesDoneTo: "2026-12-04",
		HealthDoneTo:     "2026-12-04",
		LastSyncAt:       time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	}
	if err := database.SetProgress(ctx, extended); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}
	handler, cookie := dataServer(t, data)

	rec := do(handler, dataRequest("GET", "/api/data/status", cookie))

	var got struct {
		HistoryFrom string `json:"historyFrom"`
	}
	decode(t, rec, &got)
	if got.HistoryFrom != "2024-12-04" {
		t.Errorf("historyFrom = %q, want 2024-12-04 (the backfill day)", got.HistoryFrom)
	}
}

func TestDataSourceClosedStoreErrors(t *testing.T) {
	data, database := realDataSource(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := data.Summary(t.Context()); err == nil {
		t.Error("Summary on closed store: want error")
	}
	if _, err := data.Latest(t.Context(), 1); err == nil {
		t.Error("Latest on closed store: want error")
	}
	if _, err := data.Splits(t.Context(), 1); err == nil {
		t.Error("Splits on closed store: want error")
	}
}
