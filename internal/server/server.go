// Package server builds the app's HTTP handler.
package server

import (
	"net/http"

	"github.com/dianabarsan/vibe-training/internal/config"
)

// New returns the app's handler, protected against cross-site requests.
func New(cfg config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	return http.NewCrossOriginProtection().Handler(mux)
}

// healthz needs no login: Fly polls it to check the machine.
func healthz(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("ok")) // a failed write to the client has nothing to recover
}
