package syncer

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// maxSyncBodyBytes limits the sync request body; it holds one short word.
const maxSyncBodyBytes = 1 << 10

// Routes returns the sync's routes: its status, sync, stop and fetch history.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/sync-status":              feature.syncStatus,
		"POST /api/data/sync":                    feature.sync,
		"POST /api/data/sync/stop":               feature.stopSync,
		"POST /api/data/fetch-history":           feature.fetchHistory,
		"POST /api/data/activities/{id}/refresh": feature.refreshActivity,
	}
}

// syncStatusJSON is the answer of GET /api/data/sync-status; times not set
// are null.
type syncStatusJSON struct {
	State      string     `json:"state"`
	RetryAt    *time.Time `json:"retryAt"`
	LastSyncAt *time.Time `json:"lastSyncAt"`
}

func (feature *Feature) syncStatus(writer http.ResponseWriter, request *http.Request) {
	status := feature.worker.Status(request.Context())
	server.WriteJSON(writer, http.StatusOK, syncStatusJSON{
		State:      status.State,
		RetryAt:    timePtr(status.RetryAt),
		LastSyncAt: timePtr(status.LastSyncAt),
	})
}

// syncBody is the body of POST /api/data/sync.
type syncBody struct {
	Trigger string `json:"trigger"`
}

// clientTriggers are the triggers a browser may send; the others are set by
// the server itself.
var clientTriggers = []string{
	triggerAppOpen,
	triggerTimer,
	triggerRefresh,
	triggerNewChat,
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

// fetchHistoryBody is the body of POST /api/data/fetch-history. From is
// YYYY-MM-DD and is ignored when Resume is set.
type fetchHistoryBody struct {
	From   string `json:"from"`
	Resume bool   `json:"resume"`
}

// historyRefusals maps FetchHistory's errors to their status and code.
var historyRefusals = []struct {
	err    error
	status int
	code   string
}{
	{errHistoryRunning, http.StatusConflict, "history_running"},
	{errNothingToResume, http.StatusConflict, "nothing_to_resume"},
	{errHistoryThrottled, http.StatusConflict, "throttled"},
	{errHistoryKeyRejected, http.StatusUnauthorized, "key_rejected"},
	{errHistoryForbidden, http.StatusForbidden, "permissions_error"},
	{errNotConnected, http.StatusUnauthorized, "not_connected"},
	{errSyncQueued, http.StatusConflict, "sync_queued"},
}

func (feature *Feature) fetchHistory(writer http.ResponseWriter, request *http.Request) {
	var body fetchHistoryBody
	if !server.ReadBody(writer, request, &body) {
		return
	}
	var from time.Time
	if !body.Resume {
		day, err := parseDay(body.From)
		if err != nil || day.After(dayOf(feature.worker.now(), feature.worker.location)) {
			server.WriteErrorCode(writer, http.StatusBadRequest, "bad_date", "bad date")
			return
		}
		from = day
	}
	err := feature.worker.FetchHistory(from, body.Resume)
	if err == nil {
		writer.WriteHeader(http.StatusAccepted)
		return
	}
	for _, refusal := range historyRefusals {
		if errors.Is(err, refusal.err) {
			server.WriteErrorCode(writer, refusal.status, refusal.code, refusal.err.Error())
			return
		}
	}
	server.InternalError(writer, "start fetch history", err)
}

// refreshRefusals maps RefreshActivity's errors to their status and code.
var refreshRefusals = []struct {
	err    error
	status int
	code   string
}{
	{errHistoryThrottled, http.StatusConflict, "throttled"},
	{errHistoryKeyRejected, http.StatusUnauthorized, "key_rejected"},
	{errHistoryForbidden, http.StatusForbidden, "permissions_error"},
	{errNotConnected, http.StatusUnauthorized, "not_connected"},
}

func (feature *Feature) refreshActivity(writer http.ResponseWriter, request *http.Request) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err == nil {
		err = feature.worker.RefreshActivity(id)
	}
	if err == nil {
		writer.WriteHeader(http.StatusAccepted)
		return
	}
	var numError *strconv.NumError
	if errors.As(err, &numError) || errors.Is(err, errNotARun) {
		server.WriteErrorCode(writer, http.StatusBadRequest, "bad_activity_id", "bad activity id")
		return
	}
	for _, refusal := range refreshRefusals {
		if errors.Is(err, refusal.err) {
			server.WriteErrorCode(writer, refusal.status, refusal.code, refusal.err.Error())
			return
		}
	}
	server.InternalError(writer, "refresh activity", err)
}

func timePtr(moment time.Time) *time.Time {
	if moment.IsZero() {
		return nil
	}
	return &moment
}
