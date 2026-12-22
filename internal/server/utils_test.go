package server_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/server"
)

func TestReadBody(t *testing.T) {
	tests := []struct {
		name, body string
		ok         bool
		status     int
		message    string
	}{
		{"valid", `{"text":"hi"}`, true, http.StatusOK, ""},
		{"malformed", `{"text":`, false, http.StatusBadRequest, "bad request"},
		{"unknown field", `{"txt":"hi"}`, false, http.StatusBadRequest, "bad request"},
		{"over the limit", `{"text":"` + strings.Repeat("a", server.MaxBodyBytes) + `"}`, false, http.StatusRequestEntityTooLarge, "request body too large"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			var target struct {
				Text string `json:"text"`
			}

			ok := server.ReadBody(recorder, request, &target)

			if ok != test.ok {
				t.Fatalf("ReadBody = %v, want %v", ok, test.ok)
			}
			if ok {
				if target.Text != "hi" {
					t.Errorf("text = %q, want hi", target.Text)
				}
				return
			}
			var body map[string]string
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", recorder.Body, err)
			}
			if recorder.Code != test.status || body["error"] != test.message {
				t.Errorf("answer = %d %v, want %d %q", recorder.Code, body, test.status, test.message)
			}
		})
	}
}

func TestInternalErrorHidesDetails(t *testing.T) {
	recorder := httptest.NewRecorder()

	server.InternalError(recorder, "read thing", errors.New("path /secret/place broke"))

	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "secret") {
		t.Errorf("answer = %d %s, want 500 without details", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestWriteErrorCode(t *testing.T) {
	recorder := httptest.NewRecorder()

	server.WriteErrorCode(recorder, http.StatusConflict, "history_running", "a fetch history is already running")

	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", recorder.Body, err)
	}
	want := map[string]string{"error": "a fetch history is already running", "code": "history_running"}
	if recorder.Code != http.StatusConflict || len(body) != 2 || body["error"] != want["error"] || body["code"] != want["code"] {
		t.Errorf("answer = %d %v, want 409 %v", recorder.Code, body, want)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}
