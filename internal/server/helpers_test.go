package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
)

const (
	testPassword   = "pw"
	sessionCookie  = "session"
	thirtyDaysSecs = 30 * 24 * 60 * 60
	loginAttempts  = 5
	clientA        = "1.2.3.4:1111"
	clientB        = "5.6.7.8:2222"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	// MinCost keeps the tests fast; production uses auth.HashPassword.
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword: %v", err)
	}
	return config.Config{
		PasswordHash:  string(hash),
		SessionSecret: []byte(strings.Repeat("s", 32)),
		CookieSecure:  true,
	}
}

func loginRequest(body, remoteAddr string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	return req
}

func passwordBody(password string) string {
	return `{"password":"` + password + `"}`
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// fakeData is a DataSource that records calls and returns canned values.
type fakeData struct {
	mu         sync.Mutex
	calls      map[string]int
	status     garminsync.Status
	summary    server.DataSummary
	summaryErr error
	latest     []store.Activity
	latestErr  error
	splits     []store.Split
	splitsErr  error
	gotLimit   int
	gotID      int64
}

func (f *fakeData) call(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
}

func (f *fakeData) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeData) Status() garminsync.Status { return f.status }

func (f *fakeData) Refresh() { f.call("Refresh") }

func (f *fakeData) TriggerIfStale() { f.call("TriggerIfStale") }

func (f *fakeData) FetchAnotherYear() { f.call("FetchAnotherYear") }

func (f *fakeData) Summary(context.Context) (server.DataSummary, error) {
	return f.summary, f.summaryErr
}

func (f *fakeData) Latest(_ context.Context, limit int) ([]store.Activity, error) {
	f.gotLimit = limit
	return f.latest, f.latestErr
}

func (f *fakeData) Splits(_ context.Context, id int64) ([]store.Split, error) {
	f.gotID = id
	return f.splits, f.splitsErr
}

func dataServer(t *testing.T, f server.DataSource) (http.Handler, *http.Cookie) {
	t.Helper()
	cfg := testConfig(t)
	cfg.GarminAPIKey = testGarminKey
	h := server.New(cfg, testFiles(), f)
	return h, loggedInCookie(t, h)
}

func dataRequest(method, path string, c *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	return req
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}
}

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
