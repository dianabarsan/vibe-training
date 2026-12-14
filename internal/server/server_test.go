package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/server"
)

func TestHealthz(t *testing.T) {
	handler := server.New(config.Config{}, testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != "ok" {
		t.Errorf("body = %q, want ok", got)
	}
}

func TestHealthzRejectsOtherMethods(t *testing.T) {
	handler := server.New(config.Config{}, testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", http.NoBody))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestCrossOriginPostBlocked(t *testing.T) {
	handler := server.New(config.Config{}, testFiles(), &fakeData{}, &fakeChat{}, &fakeMemory{}, &fakeSearch{})
	req := httptest.NewRequest(http.MethodPost, "/healthz", http.NoBody)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}
