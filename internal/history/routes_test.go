package history_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// startFeature starts the history feature without a model over a fresh
// database holding one pending piece.
func startFeature(t *testing.T) (*history.Feature, *db.DB) {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	err = database.InTx(t.Context(), func(tx *sql.Tx) error {
		return history.Add(t.Context(), tx, history.Piece{Type: history.TypeUserMessage, Text: "knee hurts", LinkID: 1})
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	env := llmtools.Env{DB: database, Config: config.Config{EmbeddingModel: "embed-v1"}, Now: time.Now}
	feature := history.Start(env, nil, nil, history.NewWaker())
	t.Cleanup(feature.Shutdown)
	return feature, database
}

func statusOf(t *testing.T, feature *history.Feature) *httptest.ResponseRecorder {
	t.Helper()
	handler, ok := feature.Routes()["GET /api/history/status"]
	if !ok {
		t.Fatal("no GET /api/history/status route")
	}
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, "/api/history/status", http.NoBody))
	return recorder
}

func TestStatusRoute(t *testing.T) {
	feature, _ := startFeature(t)

	rec := statusOf(t, feature)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	assertJSONEqual(t, rec.Body.String(), `{
  "model": "embed-v1",
  "embedded": 0,
  "pending": 1,
  "running": false,
  "error": ""
}`)
}

func TestStatusRouteStoreFailure(t *testing.T) {
	feature, database := startFeature(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rec := statusOf(t, feature)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}
