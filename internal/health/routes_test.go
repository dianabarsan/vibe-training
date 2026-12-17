package health_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// routeFixture is the health feature over a fresh database.
type routeFixture struct {
	feature  *health.Feature
	database *db.DB
}

func newRouteFixture(t *testing.T) routeFixture {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: time.UTC}, Now: time.Now}
	return routeFixture{feature: health.Start(env, nil, nil), database: database}
}

// call runs the handler of route ("METHOD /path" as in Routes).
func (fixture routeFixture) call(t *testing.T, route string) *httptest.ResponseRecorder {
	t.Helper()
	handler, ok := fixture.feature.Routes()[route]
	if !ok {
		t.Fatalf("no route %q", route)
	}
	method, path, _ := strings.Cut(route, " ")
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(method, path, http.NoBody))
	return recorder
}

func closeNow(t *testing.T, database *db.DB) {
	t.Helper()
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestHealthRoutes(t *testing.T) {
	got := slices.Sorted(maps.Keys(newRouteFixture(t).feature.Routes()))
	if want := []string{"GET /api/data/health-count"}; !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestHealthCount(t *testing.T) {
	fixture := newRouteFixture(t)
	if got := strings.TrimSpace(fixture.call(t, "GET /api/data/health-count").Body.String()); got != `{"health":{}}` {
		t.Errorf("empty store body = %s", got)
	}
	for _, day := range []string{"2026-12-02", "2026-12-03"} {
		if err := health.UpsertDay(t.Context(), fixture.database, health.TypeSleep, day, []byte(`{}`)); err != nil {
			t.Fatalf("UpsertDay: %v", err)
		}
	}

	rec := fixture.call(t, "GET /api/data/health-count")

	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"health":{"sleep":2}}` {
		t.Errorf("got %d %s", rec.Code, got)
	}
}

func TestHealthCountError(t *testing.T) {
	fixture := newRouteFixture(t)
	closeNow(t, fixture.database)
	rec := fixture.call(t, "GET /api/data/health-count")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "closed") {
		t.Errorf("got %d %s, want 500 without the database's words", rec.Code, rec.Body)
	}
}
