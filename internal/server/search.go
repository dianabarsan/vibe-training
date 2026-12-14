package server

import (
	"context"
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/search"
)

// SearchStatusSource reports how far the past-search embedding has got.
// *search.Embedder is the real one.
type SearchStatusSource interface {
	Status(ctx context.Context) (search.Status, error)
}

type searchHandlers struct {
	source SearchStatusSource
}

// SearchRoutes is the search status feature.
func SearchRoutes(source SearchStatusSource) Feature {
	return &searchHandlers{source: source}
}

func (handlers *searchHandlers) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/search/status": handlers.status,
	}
}

// searchStatusJSON is the body of GET /api/search/status (plan decision 19).
type searchStatusJSON struct {
	Model    string `json:"model"`
	Embedded int    `json:"embedded"`
	Pending  int    `json:"pending"`
	Running  bool   `json:"running"`
	Error    string `json:"error"`
}

func (handlers *searchHandlers) status(writer http.ResponseWriter, request *http.Request) {
	status, err := handlers.source.Status(request.Context())
	if err != nil {
		InternalError(writer, "read search status", err)
		return
	}
	WriteJSON(writer, http.StatusOK, searchStatusJSON(status))
}
