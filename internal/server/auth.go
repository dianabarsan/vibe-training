package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/config"
)

const (
	sessionCookieName = "session"
	sessionTTL        = 30 * 24 * time.Hour
	maxLoginAttempts  = 5
	loginWindow       = 15 * time.Minute
	maxLoginBodyBytes = 1 << 10
	flyClientIPHeader = "Fly-Client-IP"
	// maxConcurrentChecks caps how many bcrypt checks run at once, so a flood
	// of logins from many addresses cannot pin every CPU.
	maxConcurrentChecks = 2
	// ipv6LimitPrefixBits is the IPv6 prefix one client is assumed to own.
	ipv6LimitPrefixBits = 64
)

// loginHandlers holds what the login routes and requireLogin share.
type loginHandlers struct {
	cfg      config.Config
	sessions *auth.Sessions
	limiter  *auth.Limiter
	// checks is a semaphore with maxConcurrentChecks slots.
	checks chan struct{}
	// checkPassword is auth.CheckPassword; tests swap it to watch concurrency.
	checkPassword func(hash, plain string) bool
}

func newLoginHandlers(cfg config.Config) *loginHandlers {
	return &loginHandlers{
		cfg:           cfg,
		sessions:      auth.NewSessions(cfg.SessionSecret, cfg.PasswordHash, sessionTTL, time.Now),
		limiter:       auth.NewLimiter(maxLoginAttempts, loginWindow, time.Now),
		checks:        make(chan struct{}, maxConcurrentChecks),
		checkPassword: auth.CheckPassword,
	}
}

// login counts the attempt before reading the body, so a blocked client costs
// nothing and parallel guesses cannot beat the limit. Every request that gets
// past the limiter counts, even one with a malformed body: that keeps the rule
// simple (5 tries per window) and stops cheap junk requests from being free.
// A correct password clears the count.
func (l *loginHandlers) login(w http.ResponseWriter, r *http.Request) {
	key := l.clientKey(r)
	if !l.limiter.Try(key) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Password == "" {
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	ok, checked := l.boundedCheck(r.Context(), body.Password)
	if !checked {
		writeError(w, http.StatusServiceUnavailable, "server busy, try again")
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	l.limiter.Reset(key)
	token, expires := l.sessions.Issue()
	http.SetCookie(w, l.sessionCookie(token, expires, int(sessionTTL/time.Second)))
	w.WriteHeader(http.StatusNoContent)
}

// boundedCheck checks the password once a semaphore slot is free. If ctx ends
// first (the client gave up), it returns checked=false without checking.
func (l *loginHandlers) boundedCheck(ctx context.Context, password string) (ok, checked bool) {
	select {
	case l.checks <- struct{}{}:
	case <-ctx.Done():
		return false, false
	}
	defer func() { <-l.checks }()
	return l.checkPassword(l.cfg.PasswordHash, password), true
}

func (l *loginHandlers) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, l.sessionCookie("", time.Unix(0, 0), -1))
	w.WriteHeader(http.StatusNoContent)
}

func (l *loginHandlers) me(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"loggedIn": true})
}

// requireLogin lets only requests with a valid session cookie through.
func (l *loginHandlers) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName)
		if err != nil || !l.sessions.Valid(c.Value) {
			writeError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *loginHandlers) sessionCookie(value string, expires time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   l.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

// clientKey identifies the client for rate limiting. On Fly the real address
// is in Fly-Client-IP; anywhere else that header is client-controlled and
// would let an attacker dodge the limit, so it is ignored.
func (l *loginHandlers) clientKey(r *http.Request) string {
	if l.cfg.OnFly {
		if ip := r.Header.Get(flyClientIPHeader); ip != "" {
			return limitKey(ip)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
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

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // a failed write to the client has nothing to recover
}
