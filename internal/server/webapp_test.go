package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/server"
)

const (
	indexBody     = "<div id=root>"
	immutableHint = "immutable"
)

func TestServesIndex(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

	rec := do(handler, httptest.NewRequest(http.MethodGet, "/", http.NoBody))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "id=root") {
		t.Errorf("body = %q, want index.html", rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
}

func TestServesAsset(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

	rec := do(handler, httptest.NewRequest(http.MethodGet, "/assets/app.js", http.NoBody))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Errorf("Content-Type = %q, want javascript", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, immutableHint) {
		t.Errorf("Cache-Control = %q, want it to contain %q", got, immutableHint)
	}
}

func TestDeepLinkFallback(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"unknown page gets the app", "/settings"},
		{"nested unknown page gets the app", "/settings/profile"},
		{"directory gets the app, not a listing", "/assets/"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

			rec := do(handler, httptest.NewRequest(http.MethodGet, test.path, http.NoBody))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Body.String(); got != indexBody {
				t.Errorf("body = %q, want %q", got, indexBody)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
				t.Errorf("Cache-Control = %q, want no-cache", got)
			}
		})
	}
}

func TestPagesRejectOtherMethods(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

	rec := do(handler, httptest.NewRequest(http.MethodPut, "/settings", http.NoBody))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", got)
	}
}

func TestUnknownAPIIs404JSON(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{"unknown path", http.MethodGet, "/api/nope"},
		{"wrong method on a known path", http.MethodGet, "/api/logout"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})
			req := httptest.NewRequest(test.method, test.path, http.NoBody)
			req.AddCookie(loggedInCookie(t, handler))

			rec := do(handler, req)

			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"not found"}` {
				t.Errorf("body = %s, want not found error", got)
			}
		})
	}
}

func TestUnknownAPINeedsLogin(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

	rec := do(handler, httptest.NewRequest(http.MethodGet, "/api/nope", http.NoBody))

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

// An old cached index.html can name an asset that a newer deploy removed.
// Answering with HTML would make the browser run HTML as a script and show a
// blank page, so a missing asset must be a plain 404.
func TestMissingAssetIs404(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})

	rec := do(handler, httptest.NewRequest(http.MethodGet, "/assets/old-123.js", http.NoBody))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), indexBody) {
		t.Errorf("body = %q, want no index.html", rec.Body.String())
	}
}
