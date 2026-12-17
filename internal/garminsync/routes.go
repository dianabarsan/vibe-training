package garminsync

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// maxSyncBodyBytes limits the sync request body; it holds one short word.
const maxSyncBodyBytes = 1 << 10

// Routes returns the sync's routes: its status, the health day counts (until
// health has its own package), sync, stop sync and fetch another year.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/sync-status":  feature.syncStatus,
		"GET /api/data/health-count": feature.healthCount,
		"POST /api/data/sync":        feature.sync,
		"POST /api/data/sync/stop":   feature.stopSync,
		"POST /api/data/fetch-year":  feature.fetchYear,
	}
}

type syncStatusJSON struct {
	State        string     `json:"state"`
	RetryAt      *time.Time `json:"retryAt"`
	LastSyncAt   *time.Time `json:"lastSyncAt"`
	SkippedItems int        `json:"skippedItems"`
	Unavailable  []string   `json:"unavailable"`
	HistoryFrom  string     `json:"historyFrom"`
}

type healthCountJSON struct {
	Health map[string]int `json:"health"`
}

// syncStatus only reads: the web app asks for a sync through POST
// /api/data/sync.
func (feature *Feature) syncStatus(writer http.ResponseWriter, request *http.Request) {
	progress, err := GetProgress(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read sync progress", err)
		return
	}
	server.WriteJSON(writer, http.StatusOK, syncStatusBody(feature.worker.Status(request.Context()), progress.BackfillFrom))
}

// syncStatusBody is the JSON of GET /api/data/sync-status: an empty list, not
// null, and null for times not set. historyFrom is the day the backfill
// starts from; empty before the first sync starts.
func syncStatusBody(status Status, historyFrom string) syncStatusJSON {
	return syncStatusJSON{
		State:        status.State,
		RetryAt:      timePtr(status.RetryAt),
		LastSyncAt:   timePtr(status.LastSyncAt),
		SkippedItems: status.SkippedItems,
		Unavailable:  nonNil(status.Unavailable),
		HistoryFrom:  historyFrom,
	}
}

// healthCount answers the number of stored days per health type.
func (feature *Feature) healthCount(writer http.ResponseWriter, request *http.Request) {
	counts, err := health.Counts(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read health counts", err)
		return
	}
	server.WriteJSON(writer, http.StatusOK, healthCountJSON{Health: nonNilMap(counts)})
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
