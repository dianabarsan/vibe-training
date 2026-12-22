package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// MaxBodyBytes limits a JSON request body. 16 KB fits 8,000 characters of
// normal English text; heavy multi-byte text may be refused before a
// handler's own length check (accepted by the owner).
const MaxBodyBytes = 16 << 10

// WriteJSON answers status with value as JSON.
func WriteJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value) // a failed write to the client has nothing to recover
}

// WriteError answers status with {"error": message}.
func WriteError(writer http.ResponseWriter, status int, message string) {
	WriteJSON(writer, status, map[string]string{"error": message})
}

// WriteErrorCode answers status with {"error": message, "code": code}, for
// errors the client tells apart by code.
func WriteErrorCode(writer http.ResponseWriter, status int, code, message string) {
	WriteJSON(writer, status, map[string]string{"error": message, "code": code})
}

// InternalError logs err under what and answers 500 without its details.
func InternalError(writer http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	WriteError(writer, http.StatusInternalServerError, "internal error")
}

// ReadBody decodes a JSON body of at most MaxBodyBytes into target, refusing
// unknown fields. It answers 413 over the limit and 400 for anything else
// wrong, and reports whether the handler may go on.
func ReadBody(writer http.ResponseWriter, request *http.Request, target any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, MaxBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	err := decoder.Decode(target)
	if err == nil {
		return true
	}

	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		WriteError(writer, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	WriteError(writer, http.StatusBadRequest, "bad request")
	return false
}
