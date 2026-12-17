package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/config"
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

func send(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func findSessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookie {
			return cookie
		}
	}
	return nil
}

func getRequest(path string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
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
	cookie := findSessionCookie(send(handler, loginRequest(passwordBody(testPassword), clientA)))
	if cookie == nil {
		t.Fatal("no session cookie from login")
	}
	return cookie
}
