package garminconnector_test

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

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

func TestRequestCounterCountsRoundTrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	counter := &garminconnector.RequestCounter{}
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
	mutex sync.Mutex
	paths []string
	// forbidActivities makes the activity list answer 403.
	forbidActivities bool
}

func (api *garminAPI) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	api.mutex.Lock()
	api.paths = append(api.paths, request.URL.Path)
	forbid := api.forbidActivities
	api.mutex.Unlock()
	path := request.URL.Path
	switch {
	case strings.HasPrefix(path, "/personalapitoken-service/"):
		_, _ = writer.Write([]byte(fakeToken()))
	case strings.HasPrefix(path, "/activitylist-service/") && forbid:
		writer.WriteHeader(http.StatusForbidden)
	case strings.HasPrefix(path, "/activitylist-service/"):
		if request.URL.Query().Get("start") == "0" {
			_, _ = writer.Write([]byte(`[
  {
    "activityId": 42,
    "activityType": {
      "typeKey": "running"
    },
    "startTimeGMT": "2026-12-01 07:00:00"
  }
]`))
			return
		}
		_, _ = writer.Write([]byte(`[]`))
	case strings.HasSuffix(path, "/details"):
		_, _ = writer.Write([]byte(seriesJSON(1000)))
	case strings.HasPrefix(path, "/usersummary-service/"):
		_, _ = writer.Write([]byte(`{
  "data": [
    {
      "calendarDate": "2026-12-01"
    }
  ]
}`))
	case strings.HasPrefix(path, "/hrv-service/"):
		_, _ = writer.Write([]byte(`{
  "hrvSummaries": [
    {
      "calendarDate": "2026-12-01"
    }
  ]
}`))
	default: // sleep and VO2 max answer plain lists
		_, _ = writer.Write([]byte(`[
  {
    "calendarDate": "2026-12-01",
    "generic": {
      "calendarDate": "2026-12-01"
    }
  }
]`))
	}
}

// testFrom and testTo are the day range the Garmin client tests ask for.
var testFrom, testTo = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

// newTestGarmin returns a Garmin client against a fake API.
func newTestGarmin(t *testing.T) (*garminAPI, garminconnector.Garmin) {
	t.Helper()
	api := &garminAPI{}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return api, garminconnector.NewGarmin("test-key", server.URL)
}

// fetchEachType asks garmin for every type of data once and checks the answers.
func fetchEachType(t *testing.T, garmin garminconnector.Garmin) {
	t.Helper()
	ctx := t.Context()
	if activities, err := garmin.Activities(ctx, testFrom, testTo); err != nil || len(activities) != 1 || activities[0].ID != 42 {
		t.Errorf("Activities = %+v, %v", activities, err)
	}
	if series, err := garmin.Series(ctx, 42); err != nil || len(series.Points) == 0 {
		t.Errorf("Series = %+v, %v", series, err)
	}
	if dailies, err := garmin.Dailies(ctx, testFrom, testTo); err != nil || len(dailies) != 1 || dailies[0].CalendarDate != "2026-12-01" {
		t.Errorf("Dailies = %+v, %v", dailies, err)
	}
	if sleep, err := garmin.Sleep(ctx, testFrom, testTo); err != nil || len(sleep) != 1 {
		t.Errorf("Sleep = %+v, %v", sleep, err)
	}
	if hrv, err := garmin.HRV(ctx, testFrom, testTo); err != nil || len(hrv) != 1 {
		t.Errorf("HRV = %+v, %v", hrv, err)
	}
	if vo2, err := garmin.VO2Max(ctx, testFrom, testTo); err != nil || len(vo2) != 1 {
		t.Errorf("VO2Max = %+v, %v", vo2, err)
	}
}

func TestNewGarminTalksToGarmin(t *testing.T) {
	api, garmin := newTestGarmin(t)
	fetchEachType(t, garmin)
	api.mutex.Lock()
	sent := len(api.paths)
	api.mutex.Unlock()
	// The token exchange uses its own client; every API request is counted.
	if got := garmin.RequestCount(); got != sent-1 {
		t.Errorf("RequestCount = %d, want %d (all requests but the token exchange)", got, sent-1)
	}
}

func TestNewGarminReportsForbidden(t *testing.T) {
	api, garmin := newTestGarmin(t)
	api.mutex.Lock()
	api.forbidActivities = true
	api.mutex.Unlock()
	if _, err := garmin.Activities(t.Context(), testFrom, testTo); !errors.Is(err, garminconnect.ErrForbidden) {
		t.Errorf("Activities error = %v, want ErrForbidden", err)
	}
}

func TestNewGarminSendsNothingUntilAsked(t *testing.T) {
	garmin := garminconnector.NewGarmin("test-key", "http://127.0.0.1:1")
	if garmin == nil {
		t.Fatal("NewGarmin returned nil")
	}
	if got := garmin.RequestCount(); got != 0 {
		t.Errorf("RequestCount = %d, want 0", got)
	}
}

func TestNewGarminCountsRequests(t *testing.T) {
	api := &garminAPI{}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	garmin := garminconnector.NewGarmin("test-key", server.URL)

	if _, err := garmin.Dailies(t.Context(), testFrom, testTo); err != nil {
		t.Fatal(err)
	}
	if _, err := garmin.HRV(t.Context(), testFrom, testTo); err != nil {
		t.Fatal(err)
	}

	if got := garmin.RequestCount(); got != 2 {
		t.Errorf("RequestCount = %d, want 2", got)
	}

	garmin.ResetRequestCount()
	if got := garmin.RequestCount(); got != 0 {
		t.Errorf("RequestCount after ResetRequestCount = %d, want 0", got)
	}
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
