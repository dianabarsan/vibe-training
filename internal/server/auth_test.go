package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/server"
)

func TestLoginSuccess(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	cookie := findCookie(rec, sessionCookie)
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
			handler := server.New(testConfig(t), testFiles(), &fakeData{})

			rec := do(handler, loginRequest(test.body, clientA))

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != test.wantBody {
				t.Errorf("body = %s, want %s", got, test.wantBody)
			}
			if findCookie(rec, sessionCookie) != nil {
				t.Error("session cookie set on a rejected login")
			}
		})
	}
}

func TestLoginRateLimited(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})
	for range loginAttempts {
		do(handler, loginRequest(passwordBody("nope"), clientA))
	}

	limited := do(handler, loginRequest(passwordBody(testPassword), clientA))
	other := do(handler, loginRequest(passwordBody(testPassword), clientB))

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
	handler := server.New(testConfig(t), testFiles(), &fakeData{})
	for range loginAttempts - 1 {
		do(handler, loginRequest(passwordBody("nope"), clientA))
	}
	do(handler, loginRequest(passwordBody(testPassword), clientA))
	for range loginAttempts - 1 {
		do(handler, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 after a successful login reset the count", rec.Code)
	}
}

// failWithFlyHeader makes one wrong login that arrives from addr and claims
// flyIP in the Fly-Client-IP header.
func failWithFlyHeader(handler http.Handler, addr, flyIP string) *httptest.ResponseRecorder {
	req := loginRequest(passwordBody("nope"), addr)
	req.Header.Set("Fly-Client-IP", flyIP)
	return do(handler, req)
}

func TestLoginIgnoresFlyHeaderOffFly(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{}) // OnFly is false
	for index := range loginAttempts {
		failWithFlyHeader(handler, clientA, fmt.Sprintf("9.0.0.%d", index))
	}

	rec := failWithFlyHeader(handler, clientA, "9.0.0.99")

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestLoginUsesFlyHeaderOnFly(t *testing.T) {
	cfg := testConfig(t)
	cfg.OnFly = true
	handler := server.New(cfg, testFiles(), &fakeData{})
	for index := range loginAttempts {
		// Different addresses, same Fly-Client-IP: the header is the key.
		failWithFlyHeader(handler, fmt.Sprintf("10.0.0.%d:1", index), "9.9.9.9")
	}

	limited := failWithFlyHeader(handler, "10.0.0.99:1", "9.9.9.9")
	other := do(handler, func() *http.Request {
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
	handler := server.New(cfg, testFiles(), &fakeData{})
	for range loginAttempts {
		do(handler, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestLoginRemoteAddrWithoutPort(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})
	for range loginAttempts {
		do(handler, loginRequest(passwordBody("nope"), "1.2.3.4"))
	}

	rec := do(handler, loginRequest(passwordBody(testPassword), "1.2.3.4"))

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
			handler := server.New(testConfig(t), testFiles(), &fakeData{})
			for range loginAttempts {
				do(handler, loginRequest(passwordBody("nope"), test.first))
			}

			rec := do(handler, loginRequest(passwordBody(testPassword), test.second))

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

func TestLoginFlyHeaderIPv6KeyedOnPrefix(t *testing.T) {
	cfg := testConfig(t)
	cfg.OnFly = true
	handler := server.New(cfg, testFiles(), &fakeData{})
	for index := range loginAttempts {
		failWithFlyHeader(handler, clientA, fmt.Sprintf("2001:db8:1:2::%x", index+1))
	}

	limited := failWithFlyHeader(handler, clientA, "2001:db8:1:2:abcd::1")
	other := do(handler, func() *http.Request {
		req := loginRequest(passwordBody(testPassword), clientA)
		req.Header.Set("Fly-Client-IP", "2001:db8:1:3::1")
		return req
	}())

	if limited.Code != http.StatusTooManyRequests {
		t.Errorf("same /64 status = %d, want 429", limited.Code)
	}
	if other.Code != http.StatusNoContent {
		t.Errorf("other /64 status = %d, want 204", other.Code)
	}
}

func TestCookieNotSecureLocally(t *testing.T) {
	cfg := testConfig(t)
	cfg.CookieSecure = false
	handler := server.New(cfg, testFiles(), &fakeData{})

	rec := do(handler, loginRequest(passwordBody(testPassword), clientA))

	cookie := findCookie(rec, sessionCookie)
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if cookie.Secure {
		t.Error("cookie is Secure with CookieSecure=false")
	}
}

func TestMe(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})
	login := findCookie(do(handler, loginRequest(passwordBody(testPassword), clientA)), sessionCookie)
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
			req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
			if test.cookie != nil {
				req.AddCookie(test.cookie)
			}

			rec := do(handler, req)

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
	login := findCookie(do(server.New(cfg, testFiles(), &fakeData{}), loginRequest(passwordBody(testPassword), clientA)), sessionCookie)
	if login == nil {
		t.Fatal("no session cookie from login")
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte("new password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword: %v", err)
	}
	cfg.PasswordHash = string(newHash) // same SESSION_SECRET, new password
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.AddCookie(login)

	rec := do(server.New(cfg, testFiles(), &fakeData{}), req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 after the password changed", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})

	rec := do(handler, httptest.NewRequest(http.MethodPost, "/api/logout", nil))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	cookie := findCookie(rec, sessionCookie)
	if cookie == nil || cookie.MaxAge >= 0 {
		t.Errorf("cookie = %+v, want session cookie with negative MaxAge", cookie)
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
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := server.New(testConfig(t), testFiles(), &fakeData{})
			req := loginRequest(passwordBody(testPassword), clientA)
			req.Header.Set("Sec-Fetch-Site", test.site)

			rec := do(handler, req)

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.wantStatus)
			}
		})
	}
}

func TestLoginMalformedBodyUsesUpAnAttempt(t *testing.T) {
	handler := server.New(testConfig(t), testFiles(), &fakeData{})
	do(handler, loginRequest("not json", clientA))
	for range loginAttempts - 1 {
		do(handler, loginRequest(passwordBody("nope"), clientA))
	}

	rec := do(handler, loginRequest(passwordBody(testPassword), clientA))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 after 1 malformed and %d wrong attempts", rec.Code, loginAttempts-1)
	}
}
