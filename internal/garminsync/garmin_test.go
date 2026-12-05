package garminsync_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

func TestRequestCounterCountsRoundTrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	counter := &garminsync.RequestCounter{}
	httpClient := &http.Client{Transport: counter}

	for range 3 {
		resp, err := httpClient.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if got := counter.Count(); got != 3 {
		t.Errorf("Count = %d, want 3", got)
	}
	counter.Reset()
	if got := counter.Count(); got != 0 {
		t.Errorf("Count after Reset = %d, want 0", got)
	}
}

// fakeToken is an unsigned JWT that expires in an hour, enough for the
// library's token source.
func fakeToken() string {
	enc := base64.RawURLEncoding.EncodeToString
	claims := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(time.Hour).Unix())
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(claims)) + ".sig"
}

// garminAPI is a stand-in for the Garmin Personal API that records the paths
// it was asked for.
type garminAPI struct {
	mu    sync.Mutex
	paths []string
	// forbidActivities makes the activity list answer 403.
	forbidActivities bool
}

func (api *garminAPI) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	api.mu.Lock()
	api.paths = append(api.paths, request.URL.Path)
	forbid := api.forbidActivities
	api.mu.Unlock()
	path := request.URL.Path
	switch {
	case strings.HasPrefix(path, "/personalapitoken-service/"):
		_, _ = writer.Write([]byte(fakeToken()))
	case strings.HasPrefix(path, "/activitylist-service/") && forbid:
		writer.WriteHeader(http.StatusForbidden)
	case strings.HasPrefix(path, "/activitylist-service/"):
		if request.URL.Query().Get("start") == "0" {
			_, _ = writer.Write([]byte(`[{"activityId":42,"activityType":{"typeKey":"running"},"startTimeGMT":"2026-12-01 07:00:00"}]`))
			return
		}
		_, _ = writer.Write([]byte(`[]`))
	case strings.HasSuffix(path, "/details"):
		_, _ = writer.Write([]byte(seriesJSON(1000)))
	case strings.HasPrefix(path, "/usersummary-service/"):
		_, _ = writer.Write([]byte(`{"data":[{"calendarDate":"2026-12-01"}]}`))
	case strings.HasPrefix(path, "/hrv-service/"):
		_, _ = writer.Write([]byte(`{"hrvSummaries":[{"calendarDate":"2026-12-01"}]}`))
	default: // sleep and VO2 max answer plain lists
		_, _ = writer.Write([]byte(`[{"calendarDate":"2026-12-01","generic":{"calendarDate":"2026-12-01"}}]`))
	}
}

func TestNewGarminTalksToGarmin(t *testing.T) {
	api := &garminAPI{}
	srv := httptest.NewServer(api)
	defer srv.Close()
	counter := &garminsync.RequestCounter{}
	garmin := garminsync.NewGarminAt("test-key", counter, srv.URL)
	ctx := t.Context()
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

	acts, err := garmin.Activities(ctx, from, to)
	if err != nil || len(acts) != 1 || acts[0].ID != 42 {
		t.Errorf("Activities = %+v, %v", acts, err)
	}
	series, err := garmin.Series(ctx, 42)
	if err != nil || len(series.Points) == 0 {
		t.Errorf("Series = %+v, %v", series, err)
	}
	dailies, err := garmin.Dailies(ctx, from, to)
	if err != nil || len(dailies) != 1 || dailies[0].CalendarDate != "2026-12-01" {
		t.Errorf("Dailies = %+v, %v", dailies, err)
	}
	sleep, err := garmin.Sleep(ctx, from, to)
	if err != nil || len(sleep) != 1 {
		t.Errorf("Sleep = %+v, %v", sleep, err)
	}
	hrv, err := garmin.HRV(ctx, from, to)
	if err != nil || len(hrv) != 1 {
		t.Errorf("HRV = %+v, %v", hrv, err)
	}
	vo2, err := garmin.VO2Max(ctx, from, to)
	if err != nil || len(vo2) != 1 {
		t.Errorf("VO2Max = %+v, %v", vo2, err)
	}

	api.mu.Lock()
	sent := len(api.paths)
	api.mu.Unlock()
	// The token exchange uses its own client; every API request is counted.
	if got := counter.Count(); got != sent-1 {
		t.Errorf("Count = %d, want %d (all requests but the token exchange)", got, sent-1)
	}

	api.mu.Lock()
	api.forbidActivities = true
	api.mu.Unlock()
	if _, err := garmin.Activities(ctx, from, to); !errors.Is(err, garminconnect.ErrForbidden) {
		t.Errorf("Activities error = %v, want ErrForbidden", err)
	}
}

func TestNewGarminSendsNothingUntilAsked(t *testing.T) {
	counter := &garminsync.RequestCounter{}
	if garmin := garminsync.NewGarmin("test-key", counter); garmin == nil {
		t.Fatal("NewGarmin returned nil")
	}
	if got := counter.Count(); got != 0 {
		t.Errorf("Count = %d, want 0", got)
	}
}
