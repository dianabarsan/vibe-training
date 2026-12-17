package garminsync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// latestActivitiesLimit is how many activities the Data page lists.
const latestActivitiesLimit = 20

// maxSyncBodyBytes limits the sync request body; it holds one short word.
const maxSyncBodyBytes = 1 << 10

// dataSummary is what is stored so far, for the Data page.
type dataSummary struct {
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

// Routes returns the Data page routes: sync status, activities, splits,
// sync, stop sync and fetch another year.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/status":                 feature.status,
		"GET /api/data/activities":             feature.activities,
		"GET /api/data/activities/{id}/splits": feature.splits,
		"POST /api/data/sync":                  feature.sync,
		"POST /api/data/sync/stop":             feature.stopSync,
		"POST /api/data/fetch-year":            feature.fetchYear,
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
func (feature *Feature) status(writer http.ResponseWriter, request *http.Request) {
	summary, err := feature.summary(request.Context())
	if err != nil {
		server.InternalError(writer, "read data summary", err)
		return
	}
	server.WriteJSON(writer, http.StatusOK, statusBody(feature.worker.Status(request.Context()), summary))
}

// statusBody is the JSON of GET /api/data/status: empty lists and maps, not
// null, and null for times not set.
func statusBody(status Status, summary dataSummary) statusJSON {
	return statusJSON{
		State:        status.State,
		RetryAt:      timePtr(status.RetryAt),
		LastSyncAt:   timePtr(status.LastSyncAt),
		SkippedItems: status.SkippedItems,
		Unavailable:  nonNil(status.Unavailable),
		Counts:       nonNilMap(summary.Counts),
		Health:       nonNilMap(summary.Health),
		Splits:       splitsJSON{Done: summary.SplitsDone, Total: summary.SplitsTotal},
		HistoryFrom:  summary.HistoryFrom,
	}
}

func (feature *Feature) activities(writer http.ResponseWriter, request *http.Request) {
	acts, err := activities.Latest(request.Context(), feature.database, latestActivitiesLimit)
	if err != nil {
		server.InternalError(writer, "read activities", err)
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
	server.WriteJSON(writer, http.StatusOK, out)
}

// splits answers an unknown activity with an empty list, like a run that has
// no splits, so the page needs no special case.
func (feature *Feature) splits(writer http.ResponseWriter, request *http.Request) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		server.WriteError(writer, http.StatusBadRequest, "bad activity id")
		return
	}
	splits, err := activities.Splits(request.Context(), feature.database, id)
	if err != nil {
		server.InternalError(writer, "read splits", err)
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
	server.WriteJSON(writer, http.StatusOK, out)
}

// syncBody is the body of POST /api/data/sync.
type syncBody struct {
	Trigger string `json:"trigger"`
}

// clientTriggers are the triggers a browser may send. server_start and
// fetch_year are set by the server itself.
var clientTriggers = []string{
	TriggerAppOpen,
	TriggerTimer,
	TriggerRefresh,
	TriggerNewChat,
}

func (feature *Feature) sync(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, maxSyncBodyBytes)
	var body syncBody
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		server.WriteError(writer, http.StatusBadRequest, "bad request")
		return
	}
	if !slices.Contains(clientTriggers, body.Trigger) {
		server.WriteError(writer, http.StatusBadRequest, "unknown trigger")
		return
	}
	feature.worker.Sync(body.Trigger)
	writer.WriteHeader(http.StatusNoContent)
}

func (feature *Feature) stopSync(writer http.ResponseWriter, _ *http.Request) {
	feature.worker.Stop()
	writer.WriteHeader(http.StatusNoContent)
}

func (feature *Feature) fetchYear(writer http.ResponseWriter, _ *http.Request) {
	feature.worker.FetchAnotherYear()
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

// summary counts what is stored so far.
func (feature *Feature) summary(ctx context.Context) (dataSummary, error) {
	var summary dataSummary
	var err error
	if summary.Counts, err = activities.Counts(ctx, feature.database); err != nil {
		return dataSummary{}, fmt.Errorf("activity counts: %w", err)
	}
	if summary.Health, err = HealthDayCounts(ctx, feature.database); err != nil {
		return dataSummary{}, fmt.Errorf("health counts: %w", err)
	}
	if summary.SplitsDone, summary.SplitsTotal, err = activities.SplitCounts(ctx, feature.database); err != nil {
		return dataSummary{}, fmt.Errorf("split counts: %w", err)
	}
	progress, err := GetProgress(ctx, feature.database)
	if err != nil {
		return dataSummary{}, fmt.Errorf("sync progress: %w", err)
	}
	summary.HistoryFrom = progress.BackfillFrom
	return summary, nil
}
