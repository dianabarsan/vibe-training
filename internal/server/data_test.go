package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
)

const testGarminKey = "super-secret-garmin-key"

// fakeData is a DataSource that records calls and returns canned values.
type fakeData struct {
	mu         sync.Mutex
	calls      map[string]int
	status     garminsync.Status
	summary    server.DataSummary
	summaryErr error
	latest     []store.Activity
	latestErr  error
	splits     []store.Split
	splitsErr  error
	gotLimit   int
	gotID      int64
}

func (f *fakeData) call(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
}

func (f *fakeData) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeData) Status() garminsync.Status { return f.status }
func (f *fakeData) Refresh()                  { f.call("Refresh") }
func (f *fakeData) TriggerIfStale()           { f.call("TriggerIfStale") }
func (f *fakeData) FetchAnotherYear()         { f.call("FetchAnotherYear") }

func (f *fakeData) Summary(context.Context) (server.DataSummary, error) {
	return f.summary, f.summaryErr
}

func (f *fakeData) Latest(_ context.Context, limit int) ([]store.Activity, error) {
	f.gotLimit = limit
	return f.latest, f.latestErr
}

func (f *fakeData) Splits(_ context.Context, id int64) ([]store.Split, error) {
	f.gotID = id
	return f.splits, f.splitsErr
}

func dataServer(t *testing.T, f server.DataSource) (http.Handler, *http.Cookie) {
	t.Helper()
	cfg := testConfig(t)
	cfg.GarminAPIKey = testGarminKey
	h := server.New(cfg, testFiles(), f)
	return h, loggedInCookie(t, h)
}

func dataRequest(method, path string, c *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	return req
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}
}

func TestDataRoutesNeedLogin(t *testing.T) {
	h, _ := dataServer(t, &fakeData{})
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/data/status"},
		{"GET", "/api/data/activities"},
		{"GET", "/api/data/activities/1/splits"},
		{"POST", "/api/data/refresh"},
		{"POST", "/api/data/fetch-year"},
	} {
		rec := do(h, dataRequest(r.method, r.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", r.method, r.path, rec.Code)
		}
	}
}

func TestDataStatusJSON(t *testing.T) {
	retry := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	f := &fakeData{
		status: garminsync.Status{
			State: garminsync.StateThrottled, RetryAt: retry, LastSyncAt: last,
			SkippedItems: 2, Unavailable: []string{"hrv"},
		},
		summary: server.DataSummary{
			Counts:      map[string]int{"running": 3},
			Health:      map[string]int{"sleep": 5},
			SplitsDone:  1,
			SplitsTotal: 3,
			HistoryFrom: "2025-12-01",
		},
	}
	h, c := dataServer(t, f)

	rec := do(h, dataRequest("GET", "/api/data/status", c))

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
	if n := f.count("TriggerIfStale"); n != 1 {
		t.Errorf("TriggerIfStale calls = %d, want 1", n)
	}
}

func TestDataStatusZeroTimesAndNilsAreOmittedOrEmpty(t *testing.T) {
	f := &fakeData{status: garminsync.Status{State: garminsync.StateIdle}}
	h, c := dataServer(t, f)

	rec := do(h, dataRequest("GET", "/api/data/status", c))

	var got map[string]any
	decode(t, rec, &got)
	for _, k := range []string{"retryAt", "lastSyncAt"} {
		if v, ok := got[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", k, v, ok)
		}
	}
	for _, k := range []string{"unavailable"} {
		if v, ok := got[k].([]any); !ok || len(v) != 0 {
			t.Errorf("%s = %v, want []", k, got[k])
		}
	}
	for _, k := range []string{"counts", "health"} {
		if v, ok := got[k].(map[string]any); !ok || len(v) != 0 {
			t.Errorf("%s = %v, want {}", k, got[k])
		}
	}
}

func TestDataStatusSummaryError(t *testing.T) {
	f := &fakeData{summaryErr: errors.New("db path /secret/place broke")}
	h, c := dataServer(t, f)

	rec := do(h, dataRequest("GET", "/api/data/status", c))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("body leaks internals: %s", rec.Body)
	}
}

func TestDataActivities(t *testing.T) {
	f := &fakeData{latest: []store.Activity{
		{ID: 7, Day: "2026-12-03", TypeKey: "running", Name: "Morning", DistanceM: 5000.5, DurationS: 1500},
	}}
	h, c := dataServer(t, f)

	rec := do(h, dataRequest("GET", "/api/data/activities", c))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"id":7,"day":"2026-12-03","type":"running","name":"Morning","distanceM":5000.5,"durationS":1500}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if f.gotLimit != 20 {
		t.Errorf("limit = %d, want 20", f.gotLimit)
	}
}

func TestDataActivitiesEmptyIsArray(t *testing.T) {
	h, c := dataServer(t, &fakeData{})
	rec := do(h, dataRequest("GET", "/api/data/activities", c))
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("body = %s, want []", got)
	}
}

func TestDataActivitiesError(t *testing.T) {
	h, c := dataServer(t, &fakeData{latestErr: errors.New("boom")})
	rec := do(h, dataRequest("GET", "/api/data/activities", c))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataSplits(t *testing.T) {
	f := &fakeData{splits: []store.Split{
		{Index: 1, DistanceM: 1000, DurationS: 300, AvgHR: 150.5},
		{Index: 2, DistanceM: 400, DurationS: 120, AvgHR: 155, Partial: true},
	}}
	h, c := dataServer(t, f)

	rec := do(h, dataRequest("GET", "/api/data/activities/42/splits", c))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `[{"index":1,"distanceM":1000,"durationS":300,"avgHR":150.5,"partial":false},` +
		`{"index":2,"distanceM":400,"durationS":120,"avgHR":155,"partial":true}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if f.gotID != 42 {
		t.Errorf("id = %d, want 42", f.gotID)
	}
}

func TestDataSplitsUnknownActivityIsEmptyList(t *testing.T) {
	h, c := dataServer(t, &fakeData{})
	rec := do(h, dataRequest("GET", "/api/data/activities/999/splits", c))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("got %d %s, want 200 []", rec.Code, rec.Body)
	}
}

func TestDataSplitsBadID(t *testing.T) {
	for _, id := range []string{"abc", "1.5", "-", "99999999999999999999"} {
		t.Run(id, func(t *testing.T) {
			f := &fakeData{}
			h, c := dataServer(t, f)
			rec := do(h, dataRequest("GET", "/api/data/activities/"+id+"/splits", c))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestDataSplitsError(t *testing.T) {
	h, c := dataServer(t, &fakeData{splitsErr: errors.New("boom")})
	rec := do(h, dataRequest("GET", "/api/data/activities/1/splits", c))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestDataActions(t *testing.T) {
	for _, tt := range []struct{ path, method string }{
		{"/api/data/refresh", "Refresh"},
		{"/api/data/fetch-year", "FetchAnotherYear"},
	} {
		t.Run(tt.method, func(t *testing.T) {
			f := &fakeData{}
			h, c := dataServer(t, f)

			rec := do(h, dataRequest("POST", tt.path, c))

			if rec.Code != http.StatusAccepted {
				t.Errorf("status = %d, want 202", rec.Code)
			}
			if f.count(tt.method) != 1 {
				t.Errorf("%s calls = %d, want 1", tt.method, f.count(tt.method))
			}
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want empty", rec.Body)
			}
		})
	}
}

func TestDataResponsesNeverContainGarminKey(t *testing.T) {
	f := &fakeData{
		latest: []store.Activity{{ID: 1}},
		splits: []store.Split{{Index: 1}},
	}
	h, c := dataServer(t, f)
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/data/status"},
		{"GET", "/api/data/activities"},
		{"GET", "/api/data/activities/1/splits"},
		{"POST", "/api/data/refresh"},
		{"POST", "/api/data/fetch-year"},
	} {
		rec := do(h, dataRequest(r.method, r.path, c))
		if strings.Contains(rec.Body.String(), testGarminKey) {
			t.Errorf("%s %s leaks the key", r.method, r.path)
		}
	}
}
