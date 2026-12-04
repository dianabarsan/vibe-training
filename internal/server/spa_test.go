package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dianabarsan/vibe-training/internal/server"
)

const (
	indexBody     = "<div id=root>"
	immutableHint = "immutable"
)

// testFiles stands in for the built web app.
func testFiles() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte(indexBody)},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
}

func loggedInCookie(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	c := findCookie(do(h, loginRequest(passwordBody(testPassword), clientA)), sessionCookie)
	if c == nil {
		t.Fatal("no session cookie from login")
	}
	return c
}

func TestServesIndex(t *testing.T) {
	h := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(h, httptest.NewRequest(http.MethodGet, "/", nil))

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
	h := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(h, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))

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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := server.New(testConfig(t), testFiles(), &fakeData{})

			rec := do(h, httptest.NewRequest(http.MethodGet, tt.path, nil))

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
	h := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(h, httptest.NewRequest(http.MethodPut, "/settings", nil))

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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := server.New(testConfig(t), testFiles(), &fakeData{})
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.AddCookie(loggedInCookie(t, h))

			rec := do(h, req)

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
	h := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(h, httptest.NewRequest(http.MethodGet, "/api/nope", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

// An old cached index.html can name an asset that a newer deploy removed.
// Answering with HTML would make the browser run HTML as a script and show a
// blank page, so a missing asset must be a plain 404.
func TestMissingAssetIs404(t *testing.T) {
	h := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(h, httptest.NewRequest(http.MethodGet, "/assets/old-123.js", nil))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), indexBody) {
		t.Errorf("body = %q, want no index.html", rec.Body.String())
	}
}
