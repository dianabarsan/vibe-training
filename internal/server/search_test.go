package server_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/search"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// fakeSearch is a scripted SearchStatusSource.
type fakeSearch struct {
	status search.Status
	err    error
}

func (fake *fakeSearch) Status(context.Context) (search.Status, error) {
	return fake.status, fake.err
}

func searchHandler(t *testing.T, fake *fakeSearch) (http.Handler, *http.Cookie) {
	t.Helper()
	handler := server.New(
		testConfig(t),
		testFiles(),
		&fakeData{},
		&fakeChat{},
		&fakeMemory{},
		fake,
	)
	return handler, loggedInCookie(t, handler)
}

func TestSearchStatus(t *testing.T) {
	handler, cookie := searchHandler(t, &fakeSearch{status: search.Status{
		Model:    "openai/text-embedding-3-small",
		Embedded: 1240,
		Pending:  2560,
		Running:  true,
		Error:    "embeddings: status 429",
	}})

	rec := do(handler, dataRequest(http.MethodGet, "/api/search/status", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	assertJSONEqual(t, rec.Body.String(), `{
  "model": "openai/text-embedding-3-small",
  "embedded": 1240,
  "pending": 2560,
  "running": true,
  "error": "embeddings: status 429"
}`)
}

func TestSearchStatusNeedsLogin(t *testing.T) {
	handler, _ := searchHandler(t, &fakeSearch{})

	rec := do(handler, dataRequest(http.MethodGet, "/api/search/status", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestSearchStatusStoreFailure(t *testing.T) {
	handler, cookie := searchHandler(t, &fakeSearch{err: errors.New("disk gone")})

	rec := do(handler, dataRequest(http.MethodGet, "/api/search/status", cookie))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}
