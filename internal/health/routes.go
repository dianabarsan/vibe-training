package health

import (
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// Routes returns the health routes: the number of stored days per type.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/data/health-count": feature.healthCount,
	}
}

type healthCountJSON struct {
	Health map[string]int `json:"health"`
}

// healthCount answers the number of stored days per health type; no days
// encode as {}, not null.
func (feature *Feature) healthCount(writer http.ResponseWriter, request *http.Request) {
	counts, err := GetCountsByType(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read health counts", err)
		return
	}
	if counts == nil {
		counts = map[string]int{}
	}
	server.WriteJSON(writer, http.StatusOK, healthCountJSON{Health: counts})
}
