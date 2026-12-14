package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

// latestActivitiesLimit is how many activities the Data page lists.
const latestActivitiesLimit = 20

// maxSyncBodyBytes limits the sync request body; it holds one short word.
const maxSyncBodyBytes = 1 << 10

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
	Status(ctx context.Context) garminsync.Status
	Sync(trigger string)
	Stop()
	FetchAnotherYear()
	Summary(ctx context.Context) (DataSummary, error)
	Latest(ctx context.Context, limit int) ([]db.Activity, error)
	Splits(ctx context.Context, activityID int64) ([]db.Split, error)
}

// dataHandlers serves the /api/data routes.
type dataHandlers struct {
	data DataSource
}

// DataRoutes is the Garmin data feature: sync status, activities, splits,
// sync, stop sync and fetch another year.
func DataRoutes(data DataSource) Feature {
	return &dataHandlers{data: data}
}

func (handlers *dataHandlers) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/status":                 handlers.status,
		"GET /api/data/activities":             handlers.activities,
		"GET /api/data/activities/{id}/splits": handlers.splits,
		"POST /api/data/sync":                  handlers.sync,
		"POST /api/data/sync/stop":             handlers.stopSync,
		"POST /api/data/fetch-year":            handlers.fetchYear,
	}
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

// status only reads: the web app asks for a sync through POST /api/data/sync.
func (handlers *dataHandlers) status(writer http.ResponseWriter, request *http.Request) {
	summary, err := handlers.data.Summary(request.Context())
	if err != nil {
		InternalError(writer, "read data summary", err)
		return
	}
	status := handlers.data.Status(request.Context())
	WriteJSON(
		writer,
		http.StatusOK,
		statusJSON{
			State:        status.State,
			RetryAt:      timePtr(status.RetryAt),
			LastSyncAt:   timePtr(status.LastSyncAt),
			SkippedItems: status.SkippedItems,
			Unavailable:  nonNil(status.Unavailable),
			Counts:       nonNilMap(summary.Counts),
			Health:       nonNilMap(summary.Health),
			Splits:       splitsJSON{Done: summary.SplitsDone, Total: summary.SplitsTotal},
			HistoryFrom:  summary.HistoryFrom,
		},
	)
}

func (handlers *dataHandlers) activities(writer http.ResponseWriter, request *http.Request) {
	acts, err := handlers.data.Latest(request.Context(), latestActivitiesLimit)
	if err != nil {
		InternalError(writer, "read activities", err)
		return
	}
	out := make([]activityJSON, 0, len(acts))
	for _, activity := range acts {
		out = append(
			out,
			activityJSON{
				ID:        activity.ID,
				Day:       activity.Day,
				Type:      activity.TypeKey,
				Name:      activity.Name,
				DistanceM: activity.DistanceM,
				DurationS: activity.DurationS,
			},
		)
	}
	WriteJSON(writer, http.StatusOK, out)
}

// splits answers an unknown activity with an empty list, like a run that has
// no splits, so the page needs no special case.
func (handlers *dataHandlers) splits(writer http.ResponseWriter, request *http.Request) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(writer, http.StatusBadRequest, "bad activity id")
		return
	}
	splits, err := handlers.data.Splits(request.Context(), id)
	if err != nil {
		InternalError(writer, "read splits", err)
		return
	}
	out := make([]splitJSON, 0, len(splits))
	for _, split := range splits {
		out = append(
			out,
			splitJSON{
				Index:     split.Index,
				DistanceM: split.DistanceM,
				DurationS: split.DurationS,
				AvgHR:     split.AvgHR,
				Partial:   split.Partial,
			},
		)
	}
	WriteJSON(writer, http.StatusOK, out)
}

// syncRequest is the body of POST /api/data/sync.
type syncRequest struct {
	Trigger string `json:"trigger"`
}

// clientTriggers are the triggers a browser may send. server_start and
// fetch_year are set by the server itself.
var clientTriggers = []string{
	garminsync.TriggerAppOpen,
	garminsync.TriggerTimer,
	garminsync.TriggerRefresh,
	garminsync.TriggerNewChat,
}

func (handlers *dataHandlers) sync(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, maxSyncBodyBytes)
	var body syncRequest
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		WriteError(writer, http.StatusBadRequest, "bad request")
		return
	}
	if !slices.Contains(clientTriggers, body.Trigger) {
		WriteError(writer, http.StatusBadRequest, "unknown trigger")
		return
	}
	handlers.data.Sync(body.Trigger)
	writer.WriteHeader(http.StatusNoContent)
}

func (handlers *dataHandlers) stopSync(writer http.ResponseWriter, _ *http.Request) {
	handlers.data.Stop()
	writer.WriteHeader(http.StatusNoContent)
}

func (handlers *dataHandlers) fetchYear(writer http.ResponseWriter, _ *http.Request) {
	handlers.data.FetchAnotherYear()
	writer.WriteHeader(http.StatusAccepted)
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
	database *db.DB
}

// NewDataSource returns the DataSource backed by worker and db.
func NewDataSource(worker *garminsync.Worker, database *db.DB) DataSource {
	return workerData{Worker: worker, database: database}
}

func (source workerData) Summary(ctx context.Context) (DataSummary, error) {
	var summary DataSummary
	var err error
	if summary.Counts, err = source.database.ActivityCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("activity counts: %w", err)
	}
	if summary.Health, err = source.database.HealthDayCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("health counts: %w", err)
	}
	if summary.SplitsDone, summary.SplitsTotal, err = source.database.SplitCounts(ctx); err != nil {
		return DataSummary{}, fmt.Errorf("split counts: %w", err)
	}
	progress, err := source.database.GetProgress(ctx)
	if err != nil {
		return DataSummary{}, fmt.Errorf("sync progress: %w", err)
	}
	summary.HistoryFrom = progress.BackfillFrom
	return summary, nil
}

func (source workerData) Latest(ctx context.Context, limit int) ([]db.Activity, error) {
	return source.database.LatestActivities(ctx, limit)
}

func (source workerData) Splits(ctx context.Context, id int64) ([]db.Split, error) {
	return source.database.Splits(ctx, id)
}
