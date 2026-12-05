package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

// latestActivitiesLimit is how many activities the Data page lists.
const latestActivitiesLimit = 20

// DataSummary is what is stored so far, for the Data page.
type DataSummary struct {
	// Counts is the number of activities per type key.
	Counts map[string]int
	// Health is the number of stored days per health kind.
	Health map[string]int
	// SplitsDone and SplitsTotal count the runs whose splits are fetched.
	SplitsDone, SplitsTotal int
	// HistoryFrom is the day the backfill starts from; empty before the
	// first sync starts.
	HistoryFrom string
}

// DataSource is the Garmin data the /api/data routes read and the sync
// worker they steer.
type DataSource interface {
	Status() garminsync.Status
	Refresh()
	TriggerIfStale()
	FetchAnotherYear()
	Summary(ctx context.Context) (DataSummary, error)
	Latest(ctx context.Context, limit int) ([]store.Activity, error)
	Splits(ctx context.Context, activityID int64) ([]store.Split, error)
}

// dataHandlers serves the /api/data routes.
type dataHandlers struct {
	data DataSource
}

type statusJSON struct {
	State        string         `json:"state"`
	RetryAt      *time.Time     `json:"retryAt"`
	LastSyncAt   *time.Time     `json:"lastSyncAt"`
	SkippedItems int            `json:"skippedItems"`
	Unavailable  []string       `json:"unavailable"`
	Counts       map[string]int `json:"counts"`
	Health       map[string]int `json:"health"`
	Splits       splitsJSON     `json:"splits"`
	HistoryFrom  string         `json:"historyFrom"`
}

type splitsJSON struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type activityJSON struct {
	ID        int64   `json:"id"`
	Day       string  `json:"day"`
	Type      string  `json:"type"`
	Name      string  `json:"name"`
	DistanceM float64 `json:"distanceM"`
	DurationS float64 `json:"durationS"`
}

type splitJSON struct {
	Index     int     `json:"index"`
	DistanceM float64 `json:"distanceM"`
	DurationS float64 `json:"durationS"`
	AvgHR     float64 `json:"avgHR"`
	Partial   bool    `json:"partial"`
}

// status also nudges a stale sync, so opening the Data page refreshes it.
func (d *dataHandlers) status(w http.ResponseWriter, r *http.Request) {
	d.data.TriggerIfStale()
	sum, err := d.data.Summary(r.Context())
	if err != nil {
		internalError(w, "read data summary", err)
		return
	}
	st := d.data.Status()
	writeJSON(w, http.StatusOK, statusJSON{
		State:        st.State,
		RetryAt:      timePtr(st.RetryAt),
		LastSyncAt:   timePtr(st.LastSyncAt),
		SkippedItems: st.SkippedItems,
		Unavailable:  nonNil(st.Unavailable),
		Counts:       nonNilMap(sum.Counts),
		Health:       nonNilMap(sum.Health),
		Splits:       splitsJSON{Done: sum.SplitsDone, Total: sum.SplitsTotal},
		HistoryFrom:  sum.HistoryFrom,
	})
}

func (d *dataHandlers) activities(w http.ResponseWriter, r *http.Request) {
	acts, err := d.data.Latest(r.Context(), latestActivitiesLimit)
	if err != nil {
		internalError(w, "read activities", err)
		return
	}
	out := make([]activityJSON, 0, len(acts))
	for _, a := range acts {
		out = append(out, activityJSON{
			ID: a.ID, Day: a.Day, Type: a.TypeKey, Name: a.Name,
			DistanceM: a.DistanceM, DurationS: a.DurationS,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// splits answers an unknown activity with an empty list, like a run that has
// no splits, so the page needs no special case.
func (d *dataHandlers) splits(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad activity id")
		return
	}
	splits, err := d.data.Splits(r.Context(), id)
	if err != nil {
		internalError(w, "read splits", err)
		return
	}
	out := make([]splitJSON, 0, len(splits))
	for _, s := range splits {
		out = append(out, splitJSON{
			Index: s.Index, DistanceM: s.DistanceM, DurationS: s.DurationS,
			AvgHR: s.AvgHR, Partial: s.Partial,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *dataHandlers) refresh(w http.ResponseWriter, _ *http.Request) {
	d.data.Refresh()
	w.WriteHeader(http.StatusAccepted)
}

func (d *dataHandlers) fetchYear(w http.ResponseWriter, _ *http.Request) {
	d.data.FetchAnotherYear()
	w.WriteHeader(http.StatusAccepted)
}

// internalError logs err and answers 500 without its details.
func internalError(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// nonNil makes a nil slice encode as [] instead of null.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// nonNilMap makes a nil map encode as {} instead of null.
func nonNilMap(m map[string]int) map[string]int {
	if m == nil {
		return map[string]int{}
	}
	return m
}

// workerData joins the sync worker and the store into a DataSource.
type workerData struct {
	*garminsync.Worker
	st *store.Store
}

// NewDataSource returns the DataSource backed by worker and st.
func NewDataSource(worker *garminsync.Worker, st *store.Store) DataSource {
	return workerData{Worker: worker, st: st}
}

func (d workerData) Summary(ctx context.Context) (DataSummary, error) {
	var s DataSummary
	var err error
	if s.Counts, err = d.st.ActivityCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("activity counts: %w", err)
	}
	if s.Health, err = d.st.HealthDayCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("health counts: %w", err)
	}
	if s.SplitsDone, s.SplitsTotal, err = d.st.SplitCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("split counts: %w", err)
	}
	p, err := d.st.GetProgress(ctx)
	if err != nil {
		return DataSummary{}, fmt.Errorf("sync progress: %w", err)
	}
	s.HistoryFrom = p.BackfillFrom
	return s, nil
}

func (d workerData) Latest(ctx context.Context, limit int) ([]store.Activity, error) {
	return d.st.LatestActivities(ctx, limit)
}

func (d workerData) Splits(ctx context.Context, id int64) ([]store.Split, error) {
	return d.st.Splits(ctx, id)
}
