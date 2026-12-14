package garminsync

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// TODO(refactor Task 11): use the server helpers once chat's routes leave
// server; until then garminsync -> server -> chat -> garminsync is a cycle.

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value) // a failed write to the client has nothing to recover
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writeJSON(writer, status, map[string]string{"error": message})
}

func internalError(writer http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	writeError(writer, http.StatusInternalServerError, "internal error")
}
