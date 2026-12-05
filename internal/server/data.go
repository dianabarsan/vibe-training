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
func (handlers *dataHandlers) status(writer http.ResponseWriter, request *http.Request) {
	handlers.data.TriggerIfStale()
	summary, err := handlers.data.Summary(request.Context())
	if err != nil {
		internalError(writer, "read data summary", err)
		return
	}
	status := handlers.data.Status()
	writeJSON(writer, http.StatusOK, statusJSON{
		State:        status.State,
		RetryAt:      timePtr(status.RetryAt),
		LastSyncAt:   timePtr(status.LastSyncAt),
		SkippedItems: status.SkippedItems,
		Unavailable:  nonNil(status.Unavailable),
		Counts:       nonNilMap(summary.Counts),
		Health:       nonNilMap(summary.Health),
		Splits:       splitsJSON{Done: summary.SplitsDone, Total: summary.SplitsTotal},
		HistoryFrom:  summary.HistoryFrom,
	})
}

func (handlers *dataHandlers) activities(writer http.ResponseWriter, request *http.Request) {
	acts, err := handlers.data.Latest(request.Context(), latestActivitiesLimit)
	if err != nil {
		internalError(writer, "read activities", err)
		return
	}
	out := make([]activityJSON, 0, len(acts))
	for _, activity := range acts {
		out = append(out, activityJSON{
			ID: activity.ID, Day: activity.Day, Type: activity.TypeKey, Name: activity.Name,
			DistanceM: activity.DistanceM, DurationS: activity.DurationS,
		})
	}
	writeJSON(writer, http.StatusOK, out)
}

// splits answers an unknown activity with an empty list, like a run that has
// no splits, so the page needs no special case.
func (handlers *dataHandlers) splits(writer http.ResponseWriter, request *http.Request) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		writeError(writer, http.StatusBadRequest, "bad activity id")
		return
	}
	splits, err := handlers.data.Splits(request.Context(), id)
	if err != nil {
		internalError(writer, "read splits", err)
		return
	}
	out := make([]splitJSON, 0, len(splits))
	for _, split := range splits {
		out = append(out, splitJSON{
			Index: split.Index, DistanceM: split.DistanceM, DurationS: split.DurationS,
			AvgHR: split.AvgHR, Partial: split.Partial,
		})
	}
	writeJSON(writer, http.StatusOK, out)
}

func (handlers *dataHandlers) refresh(writer http.ResponseWriter, _ *http.Request) {
	handlers.data.Refresh()
	writer.WriteHeader(http.StatusAccepted)
}

func (handlers *dataHandlers) fetchYear(writer http.ResponseWriter, _ *http.Request) {
	handlers.data.FetchAnotherYear()
	writer.WriteHeader(http.StatusAccepted)
}

// internalError logs err and answers 500 without its details.
func internalError(writer http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	writeError(writer, http.StatusInternalServerError, "internal error")
}

func timePtr(moment time.Time) *time.Time {
	if moment.IsZero() {
		return nil
	}
	return &moment
}

// nonNil makes a nil slice encode as [] instead of null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// nonNilMap makes a nil map encode as {} instead of null.
func nonNilMap(counts map[string]int) map[string]int {
	if counts == nil {
		return map[string]int{}
	}
	return counts
}

// workerData joins the sync worker and the store into a DataSource.
type workerData struct {
	*garminsync.Worker
	db *store.Store
}

// NewDataSource returns the DataSource backed by worker and db.
func NewDataSource(worker *garminsync.Worker, db *store.Store) DataSource {
	return workerData{Worker: worker, db: db}
}

func (source workerData) Summary(ctx context.Context) (DataSummary, error) {
	var summary DataSummary
	var err error
	if summary.Counts, err = source.db.ActivityCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("activity counts: %w", err)
	}
	if summary.Health, err = source.db.HealthDayCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("health counts: %w", err)
	}
	if summary.SplitsDone, summary.SplitsTotal, err = source.db.SplitCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("split counts: %w", err)
	}
	progress, err := source.db.GetProgress(ctx)
	if err != nil {
		return DataSummary{}, fmt.Errorf("sync progress: %w", err)
	}
	summary.HistoryFrom = progress.BackfillFrom
	return summary, nil
}

func (source workerData) Latest(ctx context.Context, limit int) ([]store.Activity, error) {
	return source.db.LatestActivities(ctx, limit)
}

func (source workerData) Splits(ctx context.Context, id int64) ([]store.Split, error) {
	return source.db.Splits(ctx, id)
}
