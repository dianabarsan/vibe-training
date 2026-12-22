package syncer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities/fittest"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// call is one request the sync made to the fake Garmin.
type call struct {
	Method string // "Activities", "Download", "Dailies", "Sleep", "HRV", "VO2Max"
	From   string // YYYY-MM-DD; empty for Download
	To     string // YYYY-MM-DD; empty for Download
	ID     int64  // Download only
}

// fakeActivity is an activity the fake Garmin holds.
type fakeActivity struct {
	ID        int64
	TypeKey   string
	Day       string // local start day, YYYY-MM-DD
	DistanceM float64
	DurationS float64
}

// fakeGarmin implements garminconnector.Garmin from memory. Its answers go
// through the library's decoding, so the raw JSON is kept as Garmin's is.
type fakeGarmin struct {
	t          *testing.T
	requests   atomic.Int64
	mutex      sync.Mutex
	activities map[int64]fakeActivity
	healthDays map[string][]string // health type → days that have data
	file       []byte              // Download's answer; nil means a 1 km lap
	calls      []call
	// hook runs first on every call; a non-nil error is returned as Garmin's.
	hook func(ctx context.Context, made call) error
}

func newFakeGarmin(t *testing.T) *fakeGarmin {
	return &fakeGarmin{t: t, activities: map[int64]fakeActivity{}, healthDays: map[string][]string{}}
}

func (fake *fakeGarmin) addActivity(activity fakeActivity) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.activities[activity.ID] = activity
}

func (fake *fakeGarmin) removeActivity(id int64) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.activities, id)
}

// resetCalls forgets the calls made so far.
func (fake *fakeGarmin) resetCalls() {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.calls = nil
}

func (fake *fakeGarmin) addHealthDays(healthType string, days ...string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.healthDays[healthType] = append(fake.healthDays[healthType], days...)
}

func (fake *fakeGarmin) setHook(hook func(ctx context.Context, made call) error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hook = hook
}

// callsOf returns the calls made to method so far.
func (fake *fakeGarmin) callsOf(method string) []call {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	var out []call
	for _, made := range fake.calls {
		if made.Method == method {
			out = append(out, made)
		}
	}
	return out
}

// allCalls returns every call made so far, in order.
func (fake *fakeGarmin) allCalls() []call {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]call(nil), fake.calls...)
}

func (fake *fakeGarmin) RequestCount() int { return int(fake.requests.Load()) }

func (fake *fakeGarmin) ResetRequestCount() { fake.requests.Store(0) }

// begin records made, counts it as a request and runs the hook.
func (fake *fakeGarmin) begin(ctx context.Context, made call) error {
	fake.mutex.Lock()
	fake.calls = append(fake.calls, made)
	hook := fake.hook
	fake.mutex.Unlock()
	fake.requests.Add(1)
	if hook != nil {
		return hook(ctx, made)
	}
	return nil
}

func rangeCall(method string, from, to time.Time) call {
	return call{Method: method, From: formatDay(from), To: formatDay(to)}
}

func (fake *fakeGarmin) Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error) {
	made := rangeCall("Activities", from, to)
	if err := fake.begin(ctx, made); err != nil {
		return nil, err
	}
	fake.mutex.Lock()
	var entries []string
	for _, activity := range fake.activities {
		if activity.Day >= made.From && activity.Day <= made.To {
			entries = append(entries, activityJSON(activity))
		}
	}
	fake.mutex.Unlock()
	out, err := viaLibrary("["+strings.Join(entries, ",")+"]").Activities(ctx, garminconnect.ActivitiesOptions{})
	if err != nil {
		fake.t.Errorf("decode activities: %v", err)
	}
	return out, nil
}

func (fake *fakeGarmin) DownloadActivity(ctx context.Context, id int64, w io.Writer) error {
	if err := fake.begin(ctx, call{Method: "Download", ID: id}); err != nil {
		return err
	}
	fake.mutex.Lock()
	file := fake.file
	fake.mutex.Unlock()
	if file == nil {
		file = fittest.Zip(fake.t, oneKilometre)
	}
	_, err := w.Write(file)
	return err
}

// setFile makes every Download answer with file.
func (fake *fakeGarmin) setFile(file []byte) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.file = file
}

// oneKilometre is the lap of the fake's default file.
var oneKilometre = fittest.Lap{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 3}

func (fake *fakeGarmin) Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error) {
	return healthRange(ctx, fake, "Dailies", health.TypeDaily, from, to, calendarDate, `{"data":%s}`, (*garminconnect.Client).DailySummaries)
}

func (fake *fakeGarmin) Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error) {
	return healthRange(ctx, fake, "Sleep", health.TypeSleep, from, to, calendarDate, `%s`, (*garminconnect.Client).SleepRange)
}

func (fake *fakeGarmin) HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error) {
	return healthRange(ctx, fake, "HRV", health.TypeHRV, from, to, calendarDate, `{"hrvSummaries":%s}`, (*garminconnect.Client).HRVRange)
}

func (fake *fakeGarmin) VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
	entry := func(day string) string { return fmt.Sprintf(`{"generic":{"calendarDate":%q,"vo2MaxValue":50}}`, day) }
	vo2 := func(api *garminconnect.Client, ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
		return api.VO2Max(ctx, from, to)
	}
	return healthRange(ctx, fake, "VO2Max", health.TypeVO2Max, from, to, entry, `%s`, vo2)
}

// healthRange records a range call and returns healthType's days in it, each
// written by entry, wrapped in envelope and decoded by fetch.
func healthRange[Entry any](
	ctx context.Context,
	fake *fakeGarmin,
	method, healthType string,
	from, to time.Time,
	entry func(day string) string,
	envelope string,
	fetch func(api *garminconnect.Client, ctx context.Context, from, to time.Time) ([]Entry, error),
) ([]Entry, error) {
	made := rangeCall(method, from, to)
	if err := fake.begin(ctx, made); err != nil {
		return nil, err
	}
	fake.mutex.Lock()
	var entries []string
	for _, day := range fake.healthDays[healthType] {
		if day >= made.From && day <= made.To {
			entries = append(entries, entry(day))
		}
	}
	fake.mutex.Unlock()
	body := fmt.Sprintf(envelope, "["+strings.Join(entries, ",")+"]")
	// One day, so the library sends a single request whatever its range limit.
	oneDay := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	out, err := fetch(viaLibrary(body), ctx, oneDay, oneDay)
	if err != nil {
		fake.t.Errorf("decode %s: %v", method, err)
	}
	return out, nil
}

func calendarDate(day string) string { return fmt.Sprintf(`{"calendarDate":%q}`, day) }

// activityJSON is activity in Garmin's activity list format, starting at 07:00
// local time in UTC+2.
func activityJSON(activity fakeActivity) string {
	return fmt.Sprintf(
		`{"activityId":%d,"activityName":"Activity %d","activityType":{"typeId":1,"typeKey":%q,"parentTypeId":17},`+
			`"startTimeLocal":"%s 07:00:00","startTimeGMT":"%s 05:00:00","distance":%g,"duration":%g}`,
		activity.ID,
		activity.ID,
		activity.TypeKey,
		activity.Day,
		activity.Day,
		activity.DistanceM,
		activity.DurationS,
	)
}

// viaLibrary returns a library client that answers every request with body
// without touching the network.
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
