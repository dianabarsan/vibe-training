package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/server"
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

func TestLoginSuccess(t *testing.T) {
	h := server.New(testConfig(t), testFiles())

	rec := do(h, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	c := findCookie(rec, sessionCookie)
	if c == nil {
		t.Fatal("no session cookie")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != thirtyDaysSecs {
		t.Errorf("cookie = %+v, want HttpOnly, Secure, SameSite=Lax, Path=/, MaxAge=%d", c, thirtyDaysSecs)
	}
}

func TestLoginRejected(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{"wrong password", passwordBody("nope"), http.StatusUnauthorized, `{"error":"wrong password"}`},
		{"body that is not JSON", "not json", http.StatusBadRequest, `{"error":"bad request"}`},
		{"empty body", "", http.StatusBadRequest, `{"error":"bad request"}`},
		{"missing password", `{}`, http.StatusBadRequest, `{"error":"bad request"}`},
		{"empty password", passwordBody(""), http.StatusBadRequest, `{"error":"bad request"}`},
		{"body over the size limit", passwordBody(strings.Repeat("a", 2048)), http.StatusBadRequest, `{"error":"bad request"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := server.New(testConfig(t), testFiles())

			rec := do(h, loginRequest(tt.body, clientA))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if findCookie(rec, sessionCookie) != nil {
				t.Error("session cookie set on a rejected login")
			}
		})
	}
}

func TestLoginRateLimited(t *testing.T) {
	h := server.New(testConfig(t), testFiles())
	for range loginAttempts {
		do(h, loginRequest(passwordBody("nope"), clientA))
	}

	limited := do(h, loginRequest(passwordBody(testPassword), clientA))
	other := do(h, loginRequest(passwordBody(testPassword), clientB))

	if limited.Code != http.StatusTooManyRequests {
		t.Errorf("limited status = %d, want 429", limited.Code)
	}
	if got := strings.TrimSpace(limited.Body.String()); got != `{"error":"too many attempts, try again later"}` {
		t.Errorf("limited body = %s", got)
	}
	if findCookie(limited, sessionCookie) != nil {
		t.Error("session cookie set on a limited login")
	}
	if other.Code != http.StatusNoContent {
		t.Errorf("other client status = %d, want 204", other.Code)
	}
}

func TestLoginSuccessResetsLimit(t *testing.T) {
	h := server.New(testConfig(t), testFiles())
	for range loginAttempts - 1 {
		do(h, loginRequest(passwordBody("nope"), clientA))
	}
	do(h, loginRequest(passwordBody(testPassword), clientA))
	for range loginAttempts - 1 {
		do(h, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(h, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 after a successful login reset the count", rec.Code)
	}
}

// failWithFlyHeader makes one wrong login that arrives from addr and claims
// flyIP in the Fly-Client-IP header.
func failWithFlyHeader(h http.Handler, addr, flyIP string) *httptest.ResponseRecorder {
	req := loginRequest(passwordBody("nope"), addr)
	req.Header.Set("Fly-Client-IP", flyIP)
	return do(h, req)
}

func TestLoginIgnoresFlyHeaderOffFly(t *testing.T) {
	h := server.New(testConfig(t), testFiles()) // OnFly is false
	for i := range loginAttempts {
		failWithFlyHeader(h, clientA, fmt.Sprintf("9.0.0.%d", i))
	}

	rec := failWithFlyHeader(h, clientA, "9.0.0.99")

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestLoginUsesFlyHeaderOnFly(t *testing.T) {
	cfg := testConfig(t)
	cfg.OnFly = true
	h := server.New(cfg, testFiles())
	for i := range loginAttempts {
		// Different addresses, same Fly-Client-IP: the header is the key.
		failWithFlyHeader(h, fmt.Sprintf("10.0.0.%d:1", i), "9.9.9.9")
	}

	limited := failWithFlyHeader(h, "10.0.0.99:1", "9.9.9.9")
	other := do(h, func() *http.Request {
		req := loginRequest(passwordBody(testPassword), clientA)
		req.Header.Set("Fly-Client-IP", "8.8.8.8")
		return req
	}())

	if limited.Code != http.StatusTooManyRequests {
		t.Errorf("limited status = %d, want 429", limited.Code)
	}
	if other.Code != http.StatusNoContent {
		t.Errorf("other Fly client status = %d, want 204", other.Code)
	}
}

func TestLoginOnFlyWithoutHeaderUsesRemoteAddr(t *testing.T) {
	cfg := testConfig(t)
	cfg.OnFly = true
	h := server.New(cfg, testFiles())
	for range loginAttempts {
		do(h, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(h, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestLoginRemoteAddrWithoutPort(t *testing.T) {
	h := server.New(testConfig(t), testFiles())
	for range loginAttempts {
		do(h, loginRequest(passwordBody("nope"), "1.2.3.4"))
	}

	rec := do(h, loginRequest(passwordBody(testPassword), "1.2.3.4"))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestCookieNotSecureLocally(t *testing.T) {
	cfg := testConfig(t)
	cfg.CookieSecure = false
	h := server.New(cfg, testFiles())

	rec := do(h, loginRequest(passwordBody(testPassword), clientA))

	c := findCookie(rec, sessionCookie)
	if c == nil {
		t.Fatal("no session cookie")
	}
	if c.Secure {
		t.Error("cookie is Secure with CookieSecure=false")
	}
}

func TestMe(t *testing.T) {
	h := server.New(testConfig(t), testFiles())
	login := findCookie(do(h, loginRequest(passwordBody(testPassword), clientA)), sessionCookie)
	if login == nil {
		t.Fatal("no session cookie from login")
	}
	tests := []struct {
		name       string
		cookie     *http.Cookie
		wantStatus int
		wantBody   string
	}{
		{"no cookie is rejected", nil, http.StatusUnauthorized, `{"error":"not logged in"}`},
		{"cookie from login is accepted", login, http.StatusOK, `{"loggedIn":true}`},
		{"tampered cookie is rejected", &http.Cookie{Name: sessionCookie, Value: "tampered"}, http.StatusUnauthorized, `{"error":"not logged in"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}

			rec := do(h, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
		})
	}
}

func TestLogout(t *testing.T) {
	h := server.New(testConfig(t), testFiles())

	rec := do(h, httptest.NewRequest(http.MethodPost, "/api/logout", nil))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	c := findCookie(rec, sessionCookie)
	if c == nil || c.MaxAge >= 0 {
		t.Errorf("cookie = %+v, want session cookie with negative MaxAge", c)
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	tests := []struct {
		name       string
		site       string
		wantStatus int
	}{
		{"cross-site login is blocked", "cross-site", http.StatusForbidden},
		{"same-origin login is handled", "same-origin", http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := server.New(testConfig(t), testFiles())
			req := loginRequest(passwordBody(testPassword), clientA)
			req.Header.Set("Sec-Fetch-Site", tt.site)

			rec := do(h, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
		})
	}
}

func TestLoginMalformedBodyUsesUpAnAttempt(t *testing.T) {
	h := server.New(testConfig(t), testFiles())
	do(h, loginRequest("not json", clientA))
	for range loginAttempts - 1 {
		do(h, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(h, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 after 1 malformed and %d wrong attempts", rec.Code, loginAttempts-1)
	}
}
