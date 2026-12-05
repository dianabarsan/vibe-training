package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/dianabarsan/vibe-training/internal/config"
)

func internalLoginRequest(ctx context.Context, remoteAddr string) *http.Request {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/login", strings.NewReader(`{"password":"pw"}`))
	req.RemoteAddr = remoteAddr
	return req
}

// TestLoginBoundsConcurrentPasswordChecks runs in a synctest bubble, so
// synctest.Wait returns only once every login goroutine is durably blocked:
// inside checkPassword waiting for release, or waiting for a semaphore slot.
func TestLoginBoundsConcurrentPasswordChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handlers := newLoginHandlers(config.Config{SessionSecret: []byte(strings.Repeat("s", 32))})
		var running, peak atomic.Int32
		const requests = maxConcurrentChecks + 3
		entered := make(chan struct{}, requests)
		release := make(chan struct{})
		handlers.checkPassword = func(_, _ string) bool {
			count := running.Add(1)
			for {
				peakNow := peak.Load()
				if count <= peakNow || peak.CompareAndSwap(peakNow, count) {
					break
				}
			}
			entered <- struct{}{}
			<-release
			running.Add(-1)
			return false
		}

		codes := make(chan int, requests)
		var workers sync.WaitGroup
		for index := range requests {
			workers.Go(func() {
				rec := httptest.NewRecorder()
				// A different client each time, so the rate limiter lets all through.
				handlers.login(rec, internalLoginRequest(t.Context(), fmt.Sprintf("10.0.0.%d:1", index)))
				codes <- rec.Code
			})
		}
		synctest.Wait()
		if got := len(entered); got != maxConcurrentChecks {
			t.Errorf("password checks running at once = %d, want %d", got, maxConcurrentChecks)
		}
		close(release)
		workers.Wait()
		close(codes)

		if got := peak.Load(); got != maxConcurrentChecks {
			t.Errorf("peak concurrent checks = %d, want %d", got, maxConcurrentChecks)
		}
		for code := range codes {
			if code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", code)
			}
		}
	})
}

func TestLoginCancelledWhileWaitingSkipsCheck(t *testing.T) {
	handlers := newLoginHandlers(config.Config{SessionSecret: []byte(strings.Repeat("s", 32))})
	var checked atomic.Bool
	handlers.checkPassword = func(_, _ string) bool {
		checked.Store(true)
		return true
	}
	for range maxConcurrentChecks {
		handlers.checks <- struct{}{} // every slot busy
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	rec := httptest.NewRecorder()
	handlers.login(rec, internalLoginRequest(ctx, "10.0.0.1:1"))

	if checked.Load() {
		t.Error("password checked after the request was cancelled")
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if findSessionCookie(rec) {
		t.Error("session cookie set on a cancelled login")
	}
}

func findSessionCookie(rec *httptest.ResponseRecorder) bool {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookieName {
			return true
		}
	}
	return false
}
