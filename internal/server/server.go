// Package server builds the app's HTTP handler.
package server

import (
	"io/fs"
	"net/http"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
)

// New returns the app's handler, protected against cross-site requests.
// files holds the built web app, served for every path outside /api/. data
// backs the /api/data routes, chats the /api/chats routes and memory the
// /api/memory routes and searchStatus the /api/search/status route.
func New(cfg config.Config, files fs.FS, data DataSource, chats ChatService, memory MemoryService, searchStatus SearchStatusSource) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)

	login := newLoginHandlers(cfg)
	mux.HandleFunc("POST /api/login", login.login)
	mux.HandleFunc("POST /api/logout", login.logout)
	mux.Handle("GET /api/me", login.requireLogin(http.HandlerFunc(login.me)))

	handlers := &dataHandlers{data: data}
	chatRoutes := &chatHandlers{chat: chats}
	location := cfg.Location
	if location == nil {
		location = time.UTC
	}
	memoryRoutes := &memoryHandlers{memory: memory, location: location}
	searchRoutes := &searchHandlers{source: searchStatus}
	for pattern, handler := range map[string]http.HandlerFunc{
		"GET /api/data/status":                 handlers.status,
		"GET /api/data/activities":             handlers.activities,
		"GET /api/data/activities/{id}/splits": handlers.splits,
		"POST /api/data/sync":                  handlers.sync,
		"POST /api/data/sync/stop":             handlers.stopSync,
		"POST /api/data/fetch-year":            handlers.fetchYear,
		"GET /api/chats":                       chatRoutes.list,
		"POST /api/chats":                      chatRoutes.start,
		"GET /api/chats/status":                chatRoutes.status,
		"GET /api/chats/{id}":                  chatRoutes.get,
		"POST /api/chats/{id}/messages":        chatRoutes.send,
		"GET /api/chats/{id}/stream":           chatRoutes.stream,
		"GET /api/memory":                      memoryRoutes.get,
		"GET /api/memory/me/versions":          memoryRoutes.versions,
		"PUT /api/memory/me":                   memoryRoutes.putAboutMe,
		"POST /api/memory/me/split":            memoryRoutes.splitAgain,
		"GET /api/search/status":               searchRoutes.status,
		"PUT /api/memory/{id}":                 memoryRoutes.put,
		"DELETE /api/memory/{id}":              memoryRoutes.delete,
	} {
		mux.Handle(pattern, login.requireLogin(handler))
	}
	// Behind requireLogin so logged-out visitors can't probe which API paths exist.
	// A wrong method on a known API path also lands here (ServeMux answers 405
	// only when no pattern matches), so it gets 401 or 404 instead of 405.
	mux.Handle("/api/", login.requireLogin(http.HandlerFunc(apiNotFound)))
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
