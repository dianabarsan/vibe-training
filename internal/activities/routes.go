package activities

import (
	"net/http"
	"strconv"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// latestActivitiesLimit is how many activities the Data page lists.
const latestActivitiesLimit = 20

// Routes returns the activity routes of the Data page: the latest
// activities, one activity's splits and the stored counts.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/activities":             feature.activities,
		"GET /api/data/activities/{id}/splits": feature.splits,
		"GET /api/data/activity-count":         feature.activityCount,
	}
}

type activityCountJSON struct {
	Counts map[string]int `json:"counts"`
	Splits splitsJSON     `json:"splits"`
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

// activityCount answers the stored activities per type key and how many runs
// have their splits: empty maps, not null.
func (feature *Feature) activityCount(writer http.ResponseWriter, request *http.Request) {
	counts, err := GetCountsByType(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read activity counts", err)
		return
	}
	done, total, err := GetSplitCounts(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read split counts", err)
		return
	}
	if counts == nil {
		counts = map[string]int{}
	}
	server.WriteJSON(writer, http.StatusOK, activityCountJSON{Counts: counts, Splits: splitsJSON{Done: done, Total: total}})
}

func (feature *Feature) activities(writer http.ResponseWriter, request *http.Request) {
	acts, err := GetLatest(request.Context(), feature.database, latestActivitiesLimit)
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
	splits, err := GetSplits(request.Context(), feature.database, id)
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
