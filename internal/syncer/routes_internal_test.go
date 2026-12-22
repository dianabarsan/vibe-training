package syncer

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
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// routeFixture is a feature whose worker is not running: a request it takes
// stays queued. Its clock is 2026-12-18 08:00 in testZone.
type routeFixture struct {
	t       *testing.T
	feature *Feature
	worker  *Worker
}

func newRouteFixture(t *testing.T) routeFixture {
	t.Helper()
	now := localTime(t, "2026-12-18", "08:00")
	worker := newWorker(openTestDB(t), newFakeGarmin(t), testZone(), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
	return routeFixture{t: t, feature: &Feature{worker: worker}, worker: worker}
}

// call sends method path with body to the feature's routes.
func (fixture routeFixture) call(method, path, body string) *httptest.ResponseRecorder {
	fixture.t.Helper()
	handler, ok := fixture.feature.Routes()[method+" "+path]
	if !ok {
		fixture.t.Fatalf("no route %s %s", method, path)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequestWithContext(fixture.t.Context(), method, path, strings.NewReader(body)))
	return recorder
}

// answer decodes a JSON answer into a map.
func answer(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", recorder.Body, err)
	}
	return body
}

func TestRoutes(t *testing.T) {
	got := slices.Sorted(maps.Keys(newRouteFixture(t).feature.Routes()))
	want := []string{"GET /api/data/sync-status", "POST /api/data/fetch-history", "POST /api/data/sync", "POST /api/data/sync/stop"}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestSyncStatusRoute(t *testing.T) {
	fixture := newRouteFixture(t)

	recorder := fixture.call(http.MethodGet, "/api/data/sync-status", "")

	body := answer(t, recorder)
	if recorder.Code != http.StatusOK || !slices.Equal(slices.Sorted(maps.Keys(body)), []string{"lastSyncAt", "retryAt", "state"}) {
		t.Errorf("answer = %d %v, want 200 with state, retryAt, lastSyncAt only", recorder.Code, body)
	}
	if body["state"] != StateIdle || body["retryAt"] != nil || body["lastSyncAt"] != nil {
		t.Errorf("body = %v, want idle with null times", body)
	}
}

func TestSyncStatusRouteTimes(t *testing.T) {
	fixture := newRouteFixture(t)
	retryAt := localTime(t, "2026-12-18", "08:05")
	fixture.worker.state, fixture.worker.retryAt = StateThrottled, retryAt
	addSync(t, fixture.worker.database, localTime(t, "2026-12-18", "07:00"), true, map[string]result{"sleep": succeeded})

	body := answer(t, fixture.call(http.MethodGet, "/api/data/sync-status", ""))

	for key, want := range map[string]time.Time{"retryAt": retryAt, "lastSyncAt": localTime(t, "2026-12-18", "07:01")} {
		value, _ := body[key].(string)
		if got, err := time.Parse(time.RFC3339, value); err != nil || !got.Equal(want) {
			t.Errorf("%s = %v, want %v", key, body[key], want)
		}
	}
}

func TestSyncRoute(t *testing.T) {
	fixture := newRouteFixture(t)

	if recorder := fixture.call(http.MethodPost, "/api/data/sync", `{"trigger":"refresh"}`); recorder.Code != http.StatusNoContent {
		t.Errorf("sync = %d, want 204", recorder.Code)
	}
	if queued := <-fixture.worker.requests; queued.trigger != triggerRefresh {
		t.Errorf("queued = %+v, want a refresh", queued)
	}
}

func TestSyncRouteRejectsUnknownTrigger(t *testing.T) {
	fixture := newRouteFixture(t)
	for _, body := range []string{`{"trigger":"server_start"}`, `{"trigger":"fetch_history"}`, `{"trigger":"throttle_retry"}`, `not json`} {
		recorder := fixture.call(http.MethodPost, "/api/data/sync", body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, recorder.Code)
		}
	}
	if got := answer(t, fixture.call(http.MethodPost, "/api/data/sync", `{"trigger":"timer2"}`)); got["error"] != "unknown trigger" {
		t.Errorf("body = %v, want unknown trigger", got)
	}
	if len(fixture.worker.requests) != 0 {
		t.Error("a refused trigger queued a sync")
	}
}

func TestStopRoute(t *testing.T) {
	fixture := newRouteFixture(t)
	stopped := false
	fixture.worker.stopRun = func() { stopped = true }

	if recorder := fixture.call(http.MethodPost, "/api/data/sync/stop", ""); recorder.Code != http.StatusNoContent || !stopped {
		t.Errorf("stop = %d, stopped %v; want 204 and the run stopped", recorder.Code, stopped)
	}
}

func TestFetchHistoryRoute(t *testing.T) {
	fixture := newRouteFixture(t)

	if recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"from":"2026-10-15","resume":false}`); recorder.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s, want 202", recorder.Code, recorder.Body)
	}
	recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"from":"2026-10-15"}`)
	if body := answer(t, recorder); recorder.Code != http.StatusConflict || body["code"] != "history_running" || body["error"] != errHistoryRunning.Error() {
		t.Errorf("second = %d %v, want 409 history_running", recorder.Code, body)
	}

	<-fixture.worker.requests // the worker took it
	if recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"resume":true}`); recorder.Code != http.StatusAccepted {
		t.Errorf("resume without from = %d %s, want 202", recorder.Code, recorder.Body)
	}
}

func TestFetchHistoryRouteNothingToResume(t *testing.T) {
	fixture := newRouteFixture(t)

	recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"resume":true}`)

	if body := answer(t, recorder); recorder.Code != http.StatusConflict || body["code"] != "nothing_to_resume" {
		t.Errorf("answer = %d %v, want 409 nothing_to_resume", recorder.Code, body)
	}
}

func TestFetchHistoryRouteRefusedStates(t *testing.T) {
	for _, test := range []struct {
		name   string
		setUp  func(worker *Worker)
		status int
		code   string
	}{
		{"throttled", func(worker *Worker) { worker.state, worker.retryAt = StateThrottled, worker.now().Add(time.Minute) }, http.StatusConflict, "throttled"},
		{"key rejected", func(worker *Worker) { worker.state = StateKeyRejected }, http.StatusUnauthorized, "key_rejected"},
		{"forbidden", func(worker *Worker) { worker.state = StatePermissionsError }, http.StatusForbidden, "permissions_error"},
		{"not connected", func(worker *Worker) { worker.state = StateNotConnected }, http.StatusUnauthorized, "not_connected"},
		{"sync queued", func(worker *Worker) { worker.Sync(triggerRefresh) }, http.StatusConflict, "sync_queued"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRouteFixture(t)
			test.setUp(fixture.worker)

			recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"from":"2026-10-15"}`)

			if body := answer(t, recorder); recorder.Code != test.status || body["code"] != test.code {
				t.Errorf("answer = %d %v, want %d %s", recorder.Code, body, test.status, test.code)
			}
		})
	}
}

func TestFetchHistoryRouteBadDate(t *testing.T) {
	fixture := newRouteFixture(t)
	for _, body := range []string{`{}`, `{"from":""}`, `{"from":"2026-13-01"}`, `{"from":"2026-12-19"}`} {
		recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", body)
		if got := answer(t, recorder); recorder.Code != http.StatusBadRequest || got["error"] != "bad date" || got["code"] != "bad_date" {
			t.Errorf("%s: %d %v, want 400 bad date with code bad_date", body, recorder.Code, got)
		}
	}
	if recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"from":"2026-12-18","extra":1}`); recorder.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d, want 400", recorder.Code)
	}
}

func TestFetchHistoryRouteStoreError(t *testing.T) {
	fixture := newRouteFixture(t)
	exec(t, fixture.worker.database, "DROP TABLE fetch_history")

	if recorder := fixture.call(http.MethodPost, "/api/data/fetch-history", `{"from":"2026-12-01"}`); recorder.Code != http.StatusInternalServerError {
		t.Errorf("answer = %d, want 500", recorder.Code)
	}
}

func TestStartWithoutGarminIsNotConnected(t *testing.T) {
	env := llmtools.Env{DB: openTestDB(t), Config: config.Config{Location: testZone()}, Now: time.Now}

	feature := Start(env, nil, nil)
	state := feature.Status(t.Context()).State
	feature.Shutdown()

	if state != StateNotConnected {
		t.Errorf("state = %q, want %q", state, StateNotConnected)
	}
}
