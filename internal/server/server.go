// Package server builds the app's HTTP handler.
package server

import (
	"io/fs"
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/config"
)

// Feature is one area of the app as the server sees it: its routes, keyed by
// "METHOD /path". Every feature route is wrapped in the login check. Two
// features with the same route make New panic at startup.
type Feature interface {
	Routes() map[string]http.HandlerFunc
}

// StreamEnder is a feature with live streams to end when the server shuts
// down.
type StreamEnder interface {
	EndStreams()
}

// EndStreams ends the live streams of every feature that has them. It is the
// one place shutdown ends streams; main registers it with the HTTP server.
func EndStreams(features []Feature) {
	for _, feature := range features {
		if ender, ok := feature.(StreamEnder); ok {
			ender.EndStreams()
		}
	}
}

// New returns the app's HTTP handler. /healthz, login and logout are open;
// /api/check-auth and every feature route need login; any other /api/ path is 404;
// everything else is the built web app in files.
func New(cfg config.Config, files fs.FS, features []Feature) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)

	login := auth.NewLogin(cfg)
	mux.HandleFunc("POST /api/login", login.Login)
	mux.HandleFunc("POST /api/logout", login.Logout)
	mux.Handle("GET /api/check-auth", login.RequireLogin(http.HandlerFunc(login.CheckAuth)))

	for _, feature := range features {
		for pattern, handler := range feature.Routes() {
			mux.Handle(pattern, login.RequireLogin(handler))
		}
	}

	// Behind RequireLogin so logged-out visitors can't probe which API paths exist.
	// A wrong method on a known API path also lands here (ServeMux answers 405
	// only when no pattern matches), so it gets 401 or 404 instead of 405.
	mux.Handle("/api/", login.RequireLogin(http.HandlerFunc(apiNotFound)))
	// No method in the pattern: "GET /" would conflict with "/api/" in ServeMux,
	// so webappHandler rejects other methods itself.
	mux.Handle("/", webappHandler(files))
	return http.NewCrossOriginProtection().Handler(mux)
}

// healthz is a liveness check that needs no login, for a host's health check
// once hosting is chosen.
func healthz(writer http.ResponseWriter, _ *http.Request) {
	_, _ = writer.Write([]byte("ok")) // a failed write to the client has nothing to recover
}
