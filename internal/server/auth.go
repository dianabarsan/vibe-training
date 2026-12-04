package server

import (
	"encoding/json"
	"net"
	"net/http"
	"time"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/config"
)

const (
	sessionCookieName = "session"
	sessionTTL        = 30 * 24 * time.Hour
	maxLoginFailures  = 5
	loginWindow       = 15 * time.Minute
	maxLoginBodyBytes = 1 << 10
	flyClientIPHeader = "Fly-Client-IP"
)

// loginHandlers holds what the login routes and requireLogin share.
type loginHandlers struct {
	cfg      config.Config
	sessions *auth.Sessions
	limiter  *auth.Limiter
}

func newLoginHandlers(cfg config.Config) *loginHandlers {
	return &loginHandlers{
		cfg:      cfg,
		sessions: auth.NewSessions(cfg.SessionSecret, sessionTTL, time.Now),
		limiter:  auth.NewLimiter(maxLoginFailures, loginWindow, time.Now),
	}
}

// login checks the limiter before the password, so a blocked client learns
// nothing about whether its guess was right.
func (l *loginHandlers) login(w http.ResponseWriter, r *http.Request) {
	key := l.clientKey(r)
	if !l.limiter.Allowed(key) {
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
	if !auth.CheckPassword(l.cfg.PasswordHash, body.Password) {
		l.limiter.Fail(key)
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	l.limiter.Reset(key)
	token, expires := l.sessions.Issue()
	http.SetCookie(w, l.sessionCookie(token, expires, int(sessionTTL/time.Second)))
	w.WriteHeader(http.StatusNoContent)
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
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // a failed write to the client has nothing to recover
}
