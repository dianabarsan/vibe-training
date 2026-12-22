package auth

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
)

const (
	sessionCookieName = "session"
	sessionTTL        = 30 * 24 * time.Hour
	maxLoginAttempts  = 5
	loginWindow       = 15 * time.Minute
	maxLoginBodyBytes = 1 << 10
	// maxConcurrentChecks caps how many bcrypt checks run at once, so a flood
	// of logins from many addresses cannot pin every CPU.
	maxConcurrentChecks = 2
	// ipv6LimitPrefixBits is the IPv6 prefix one client is assumed to own.
	ipv6LimitPrefixBits = 64
)

// Login holds the login, logout and "am I logged in" routes, and the login
// check every other /api/ route is wrapped in. The server mounts them; they
// are not in the feature list, because login and logout must stay open.
type Login struct {
	cfg      config.Config
	sessions *Sessions
	limiter  *Limiter
	// checks is a semaphore with maxConcurrentChecks slots.
	checks chan struct{}
	// checkPassword is CheckPassword; tests swap it to watch concurrency.
	checkPassword func(hash, plain string) bool
}

// NewLogin returns the login routes and check for cfg's password and
// session secret.
func NewLogin(cfg config.Config) *Login {
	return &Login{
		cfg:           cfg,
		sessions:      NewSessions(cfg.SessionSecret, cfg.PasswordHash, sessionTTL, time.Now),
		limiter:       NewLimiter(maxLoginAttempts, loginWindow, time.Now),
		checks:        make(chan struct{}, maxConcurrentChecks),
		checkPassword: CheckPassword,
	}
}

// login counts the attempt before reading the body, so a blocked client costs
// nothing and parallel guesses cannot beat the limit. Every request that gets
// past the limiter counts, even one with a malformed body: that keeps the rule
// simple (5 tries per window) and stops cheap junk requests from being free.
// A correct password clears the count.
// Login is POST /api/login.
func (handlers *Login) Login(writer http.ResponseWriter, request *http.Request) {
	key := handlers.clientKey(request)
	if !handlers.limiter.Try(key) {
		writeError(writer, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxLoginBodyBytes)
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil || body.Password == "" {
		writeError(writer, http.StatusBadRequest, "bad request")
		return
	}
	ok, checked := handlers.boundedCheck(request.Context(), body.Password)
	if !checked {
		writeError(writer, http.StatusServiceUnavailable, "server busy, try again")
		return
	}
	if !ok {
		writeError(writer, http.StatusUnauthorized, "wrong password")
		return
	}
	handlers.limiter.Reset(key)
	token, expires := handlers.sessions.Issue()
	http.SetCookie(writer, handlers.sessionCookie(token, expires, int(sessionTTL/time.Second)))
	writer.WriteHeader(http.StatusNoContent)
}

// boundedCheck checks the password once a semaphore slot is free. If ctx ends
// first (the client gave up), it returns checked=false without checking.
func (handlers *Login) boundedCheck(ctx context.Context, password string) (ok, checked bool) {
	select {
	case handlers.checks <- struct{}{}:
	case <-ctx.Done():
		return false, false
	}
	defer func() { <-handlers.checks }()
	return handlers.checkPassword(handlers.cfg.PasswordHash, password), true
}

// Logout is POST /api/logout.
func (handlers *Login) Logout(writer http.ResponseWriter, _ *http.Request) {
	http.SetCookie(writer, handlers.sessionCookie("", time.Unix(0, 0), -1))
	writer.WriteHeader(http.StatusNoContent)
}

// CheckAuth is GET /api/check-auth; it is reached only through RequireLogin.
func (handlers *Login) CheckAuth(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]bool{"loggedIn": true})
}

// RequireLogin lets only requests with a valid session cookie through.
func (handlers *Login) RequireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		cookie, err := request.Cookie(sessionCookieName)
		if err != nil || !handlers.sessions.Valid(cookie.Value) {
			writeError(writer, http.StatusUnauthorized, "not logged in")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func (handlers *Login) sessionCookie(value string, expires time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   handlers.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

// clientKey identifies the client for rate limiting by the connection's
// address. Client headers such as X-Forwarded-For are ignored because the
// client controls them and could dodge the limit.
func (handlers *Login) clientKey(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	return limitKey(host)
}

// limitKey turns a client IP into its rate-limit bucket. An IPv6 client
// usually owns a whole /64 and can pick a fresh address for every guess, so
// IPv6 is keyed on its /64 prefix. IPv4 (also when written IPv4-mapped) is
// keyed on the full address. Anything unparsable is used as is.
func limitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, ipv6LimitPrefixBits).Masked().String()
}

// writeError and writeJSON are the auth package's own copies of the server
// helpers: the server imports auth, so auth can't import the server.
func writeError(writer http.ResponseWriter, status int, message string) {
	writeJSON(writer, status, map[string]string{"error": message})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value) // a failed write to the client has nothing to recover
}
