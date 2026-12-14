package memories

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// TODO(refactor Task 11): use the server helpers once chat's routes leave
// server; until then memories -> server -> chat -> memories is a cycle.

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

// maxBodyBytes caps a JSON request body.
const maxBodyBytes = 16 << 10

func readBody(writer http.ResponseWriter, request *http.Request, target any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, maxBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	err := decoder.Decode(target)
	if err == nil {
		return true
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeError(writer, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	writeError(writer, http.StatusBadRequest, "bad request")
	return false
}
