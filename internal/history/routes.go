package history

import (
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// Routes returns the embedding status route.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/history/status": feature.status,
	}
}

// statusJSON is the body of GET /api/history/status ; the owner calls it by hand to see
// how far the embedding has got.
type statusJSON struct {
	Model    string `json:"model"`
	Embedded int    `json:"embedded"`
	Pending  int    `json:"pending"`
	Running  bool   `json:"running"`
	Error    string `json:"error"`
}

func (feature *Feature) status(writer http.ResponseWriter, request *http.Request) {
	status, err := feature.embedder.Status(request.Context())
	if err != nil {
		server.InternalError(writer, "read history status", err)
		return
	}
	server.WriteJSON(writer, http.StatusOK, statusJSON(status))
}
