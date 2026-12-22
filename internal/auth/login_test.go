package auth_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/config"
)

func TestLoginSuccess(t *testing.T) {
	handler := loginRoutes(testConfig(t))

	rec := send(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	cookie := findSessionCookie(rec)
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != thirtyDaysSecs {
		t.Errorf("cookie = %+v, want HttpOnly, Secure, SameSite=Lax, Path=/, MaxAge=%d", cookie, thirtyDaysSecs)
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
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := loginRoutes(testConfig(t))

			rec := send(handler, loginRequest(test.body, clientA))

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != test.wantBody {
				t.Errorf("body = %s, want %s", got, test.wantBody)
			}
			if findSessionCookie(rec) != nil {
				t.Error("session cookie set on a rejected login")
			}
		})
	}
}

func TestLoginRateLimited(t *testing.T) {
	handler := loginRoutes(testConfig(t))
	for range loginAttempts {
		send(handler, loginRequest(passwordBody("nope"), clientA))
	}

	limited := send(handler, loginRequest(passwordBody(testPassword), clientA))
	other := send(handler, loginRequest(passwordBody(testPassword), clientB))

	if limited.Code != http.StatusTooManyRequests {
		t.Errorf("limited status = %d, want 429", limited.Code)
	}
	if got := strings.TrimSpace(limited.Body.String()); got != `{"error":"too many attempts, try again later"}` {
		t.Errorf("limited body = %s", got)
	}
	if findSessionCookie(limited) != nil {
		t.Error("session cookie set on a limited login")
	}
	if other.Code != http.StatusNoContent {
		t.Errorf("other client status = %d, want 204", other.Code)
	}
}

func TestLoginSuccessResetsLimit(t *testing.T) {
	handler := loginRoutes(testConfig(t))
	for range loginAttempts - 1 {
		send(handler, loginRequest(passwordBody("nope"), clientA))
	}
	send(handler, loginRequest(passwordBody(testPassword), clientA))
	for range loginAttempts - 1 {
		send(handler, loginRequest(passwordBody("nope"), clientA))
	}

	rec := send(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 after a successful login reset the count", rec.Code)
	}
}

// failWithHeader makes one wrong login that arrives from addr and claims
// value in the named request header.
func failWithHeader(handler http.Handler, addr, header, value string) *httptest.ResponseRecorder {
	req := loginRequest(passwordBody("nope"), addr)
	req.Header.Set(header, value)
	return send(handler, req)
}

func TestLoginIgnoresClientIPHeaders(t *testing.T) {
	for _, header := range []string{"Fly-Client-IP", "X-Forwarded-For"} {
		t.Run(header, func(t *testing.T) {
			handler := loginRoutes(testConfig(t))
			for index := range loginAttempts {
				failWithHeader(handler, clientA, header, fmt.Sprintf("9.0.0.%d", index))
			}

			rec := failWithHeader(handler, clientA, header, "9.0.0.99")

			if rec.Code != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429", rec.Code)
			}
		})
	}
}

func TestLoginRemoteAddrWithoutPort(t *testing.T) {
	handler := loginRoutes(testConfig(t))
	for range loginAttempts {
		send(handler, loginRequest(passwordBody("nope"), "1.2.3.4"))
	}

	rec := send(handler, loginRequest(passwordBody(testPassword), "1.2.3.4"))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

// TestLoginLimitKey checks which client addresses share a rate-limit bucket:
// after five wrong logins from first, a right login from second is refused
// only when both fall in the same bucket.
func TestLoginLimitKey(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		shared        bool
	}{
		{"IPv6 in the same /64", "[2001:db8:1:2::1]:1111", "[2001:db8:1:2:ffff:ffff:ffff:fffe]:2222", true},
		{"IPv6 in different /64s", "[2001:db8:1:2::1]:1111", "[2001:db8:1:3::1]:1111", false},
		{"IPv4 keyed on the full address", "1.2.3.4:1111", "1.2.3.5:1111", false},
		{"IPv4-mapped IPv6 same as plain IPv4", "[::ffff:1.2.3.4]:1111", "1.2.3.4:2222", true},
		{"IPv4-mapped IPv6 keyed on the full address", "[::ffff:1.2.3.4]:1111", "[::ffff:1.2.3.5]:1111", false},
		{"IPv6 zone ignored", "[fe80::1%eth0]:1111", "[fe80::2%eth1]:1111", true},
		{"unparsable address used as is", "not-an-ip", "not-an-ip", true},
		{"different unparsable addresses", "not-an-ip", "also-not-an-ip", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := loginRoutes(testConfig(t))
			for range loginAttempts {
				send(handler, loginRequest(passwordBody("nope"), test.first))
			}

			rec := send(handler, loginRequest(passwordBody(testPassword), test.second))

			want := http.StatusNoContent
			if test.shared {
				want = http.StatusTooManyRequests
			}
			if rec.Code != want {
				t.Errorf("status = %d, want %d", rec.Code, want)
			}
		})
	}
}

func TestCookieNotSecureLocally(t *testing.T) {
	cfg := testConfig(t)
	cfg.CookieSecure = false
	handler := loginRoutes(cfg)

	rec := send(handler, loginRequest(passwordBody(testPassword), clientA))

	cookie := findSessionCookie(rec)
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if cookie.Secure {
		t.Error("cookie is Secure with CookieSecure=false")
	}
}

func TestMe(t *testing.T) {
	handler := loginRoutes(testConfig(t))
	login := findSessionCookie(send(handler, loginRequest(passwordBody(testPassword), clientA)))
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
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/check-auth", http.NoBody)
			if test.cookie != nil {
				req.AddCookie(test.cookie)
			}

			rec := send(handler, req)

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != test.wantBody {
				t.Errorf("body = %s, want %s", got, test.wantBody)
			}
		})
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	cfg := testConfig(t)
	login := findSessionCookie(send(loginRoutes(cfg), loginRequest(passwordBody(testPassword), clientA)))
	if login == nil {
		t.Fatal("no session cookie from login")
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte("new password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword: %v", err)
	}
	cfg.PasswordHash = string(newHash) // same SESSION_SECRET, new password
	req := httptest.NewRequest(http.MethodGet, "/api/check-auth", http.NoBody)
	req.AddCookie(login)

	rec := send(loginRoutes(cfg), req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 after the password changed", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	handler := loginRoutes(testConfig(t))

	rec := send(handler, httptest.NewRequest(http.MethodPost, "/api/logout", http.NoBody))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	cookie := findSessionCookie(rec)
	if cookie == nil || cookie.MaxAge >= 0 {
		t.Errorf("cookie = %+v, want session cookie with negative MaxAge", cookie)
	}
}

func TestLoginMalformedBodyUsesUpAnAttempt(t *testing.T) {
	handler := loginRoutes(testConfig(t))
	send(handler, loginRequest("not json", clientA))
	for range loginAttempts - 1 {
		send(handler, loginRequest(passwordBody("nope"), clientA))
	}

	rec := send(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 after 1 malformed and %d wrong attempts", rec.Code, loginAttempts-1)
	}
}

// loginRoutes mounts the login routes the way the server does, without the
// rest of the server.
func loginRoutes(cfg config.Config) http.Handler {
	login := auth.NewLogin(cfg)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", login.Login)
	mux.HandleFunc("POST /api/logout", login.Logout)
	mux.Handle("GET /api/check-auth", login.RequireLogin(http.HandlerFunc(login.CheckAuth)))
	return mux
}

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
