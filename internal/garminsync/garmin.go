package garminsync

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"
)

// Garmin is the part of Garmin Connect the worker reads. Each method is one
// logical fetch; the library may split it into several HTTP requests (pages,
// or ranges longer than an endpoint allows), which RequestCounter counts.
type Garmin interface {
	Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error)
	Series(ctx context.Context, id int64) (garminconnect.ActivitySeries, error)
	Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error)
	Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error)
	HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error)
	VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error)
}

// RequestCounter is an http.RoundTripper that counts the requests sent
// through it, so a throttle can be logged with how many requests led to it.
// The zero value sends requests with http.DefaultTransport.
type RequestCounter struct {
	n atomic.Int64
}

// RoundTrip counts the request and sends it.
func (c *RequestCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// Reset starts a new count, at the start of each sync run.
func (c *RequestCounter) Reset() { c.n.Store(0) }

// Count returns the requests sent since the last Reset.
func (c *RequestCounter) Count() int { return int(c.n.Load()) }

// NewGarmin returns a Garmin backed by the Garmin Connect Personal API, with
// every request counted by counter.
func NewGarmin(apiKey string, counter *RequestCounter) Garmin {
	return newGarmin(apiKey, counter, garminconnect.DefaultBaseURL)
}

// newGarmin is NewGarmin against another host, so tests can use a local server.
func newGarmin(apiKey string, counter *RequestCounter, baseURL string) Garmin {
	return client{garminconnect.New(
		garminconnect.WithTokenSource(auth.NewTokenSource(apiKey, auth.WithBaseURL(baseURL))),
		garminconnect.WithHTTPClient(&http.Client{Transport: counter}),
		garminconnect.WithBaseURL(baseURL),
	)}
}

// client adapts the library's client to Garmin.
type client struct{ c *garminconnect.Client }

// Activities returns every activity in [from, to], multisport parts included.
func (g client) Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error) {
	var out []garminconnect.Activity
	opts := garminconnect.ActivitiesOptions{StartDate: from, EndDate: to, IncludeChildren: true}
	for a, err := range g.c.AllActivities(ctx, opts) {
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (g client) Series(ctx context.Context, id int64) (garminconnect.ActivitySeries, error) {
	return g.c.ActivitySeries(ctx, id)
}

func (g client) Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error) {
	return g.c.DailySummaries(ctx, from, to)
}

func (g client) Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error) {
	return g.c.SleepRange(ctx, from, to)
}

func (g client) HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error) {
	return g.c.HRVRange(ctx, from, to)
}

func (g client) VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error) {
	return g.c.VO2Max(ctx, from, to)
}
