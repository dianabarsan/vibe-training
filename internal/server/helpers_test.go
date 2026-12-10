package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

func do(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

// fakeData is a DataSource that records calls and returns canned values.
type fakeData struct {
	mu         sync.Mutex
	calls      map[string]int
	triggers   []string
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

func (fake *fakeData) call(name string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.calls == nil {
		fake.calls = map[string]int{}
	}
	fake.calls[name]++
}

func (fake *fakeData) count(name string) int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.calls[name]
}

func (fake *fakeData) Status(context.Context) garminsync.Status { return fake.status }

func (fake *fakeData) Sync(trigger string) {
	fake.mu.Lock()
	fake.triggers = append(fake.triggers, trigger)
	fake.mu.Unlock()
	fake.call("Sync")
}

func (fake *fakeData) Stop() { fake.call("Stop") }

// syncTriggers returns the triggers Sync was called with, in order.
func (fake *fakeData) syncTriggers() []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return slices.Clone(fake.triggers)
}

func (fake *fakeData) FetchAnotherYear() { fake.call("FetchAnotherYear") }

func (fake *fakeData) Summary(context.Context) (server.DataSummary, error) {
	return fake.summary, fake.summaryErr
}

func (fake *fakeData) Latest(_ context.Context, limit int) ([]store.Activity, error) {
	fake.gotLimit = limit
	return fake.latest, fake.latestErr
}

func (fake *fakeData) Splits(_ context.Context, id int64) ([]store.Split, error) {
	fake.gotID = id
	return fake.splits, fake.splitsErr
}

func dataServer(t *testing.T, data server.DataSource) (http.Handler, *http.Cookie) {
	t.Helper()
	cfg := testConfig(t)
	cfg.GarminAPIKey = testGarminKey
	handler := server.New(cfg, testFiles(), data, &fakeChat{}, &fakeMemory{}, &fakeSearch{})
	return handler, loggedInCookie(t, handler)
}

func dataRequest(method, path string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func dataRequestWithBody(method, path string, cookie *http.Cookie, body string) *http.Request {
	req := dataRequest(method, path, cookie)
	req.Body = io.NopCloser(strings.NewReader(body))
	return req
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, value any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), value); err != nil {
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

func loggedInCookie(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	cookie := findCookie(do(handler, loginRequest(passwordBody(testPassword), clientA)), sessionCookie)
	if cookie == nil {
		t.Fatal("no session cookie from login")
	}
	return cookie
}
