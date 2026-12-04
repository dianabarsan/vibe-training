// Package server builds the app's HTTP handler.
package server

import (
	"io/fs"
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/config"
)

// New returns the app's handler, protected against cross-site requests.
// files holds the built web app, served for every path outside /api/. data
// backs the /api/data routes.
func New(cfg config.Config, files fs.FS, data DataSource) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)

	login := newLoginHandlers(cfg)
	mux.HandleFunc("POST /api/login", login.login)
	mux.HandleFunc("POST /api/logout", login.logout)
	mux.Handle("GET /api/me", login.requireLogin(http.HandlerFunc(login.me)))

	d := &dataHandlers{data: data}
	for pattern, h := range map[string]http.HandlerFunc{
		"GET /api/data/status":                 d.status,
		"GET /api/data/activities":             d.activities,
		"GET /api/data/activities/{id}/splits": d.splits,
		"POST /api/data/refresh":               d.refresh,
		"POST /api/data/fetch-year":            d.fetchYear,
	} {
		mux.Handle(pattern, login.requireLogin(h))
	}
	// Behind requireLogin so logged-out visitors can't probe which API paths exist.
	// A wrong method on a known API path also lands here (ServeMux answers 405
	// only when no pattern matches), so it gets 401 or 404 instead of 405.
	mux.Handle("/api/", login.requireLogin(http.HandlerFunc(apiNotFound)))
	// No method in the pattern: "GET /" would conflict with "/api/" in ServeMux,
	// so spaHandler rejects other methods itself.
	mux.Handle("/", spaHandler(files))
	return http.NewCrossOriginProtection().Handler(mux)
}

// healthz needs no login: Fly polls it to check the machine.
func healthz(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("ok")) // a failed write to the client has nothing to recover
}
