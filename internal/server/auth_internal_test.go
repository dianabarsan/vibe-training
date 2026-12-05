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

// blockingCheck is a password check that waits for release, counting the
// checks running at once and the peak of that count.
type blockingCheck struct {
	running, peak atomic.Int32
	entered       chan struct{}
	release       chan struct{}
}

func newBlockingCheck(requests int) *blockingCheck {
	return &blockingCheck{entered: make(chan struct{}, requests), release: make(chan struct{})}
}

// check counts itself in, waits for release and refuses the password.
func (check *blockingCheck) check(_, _ string) bool {
	count := check.running.Add(1)
	for {
		peakNow := check.peak.Load()
		if count <= peakNow || check.peak.CompareAndSwap(peakNow, count) {
			break
		}
	}
	check.entered <- struct{}{}
	<-check.release
	check.running.Add(-1)
	return false
}

// loginFromManyClients sends requests logins at once, each from another
// client so the rate limiter lets all through, and returns their statuses.
func loginFromManyClients(t *testing.T, handlers *loginHandlers, requests int, whileBlocked func()) []int {
	t.Helper()
	codes := make(chan int, requests)
	var workers sync.WaitGroup
	for index := range requests {
		workers.Go(func() {
			recorder := httptest.NewRecorder()
			handlers.login(recorder, internalLoginRequest(t.Context(), fmt.Sprintf("10.0.0.%d:1", index)))
			codes <- recorder.Code
		})
	}
	synctest.Wait()
	whileBlocked()
	workers.Wait()
	close(codes)
	var statuses []int
	for code := range codes {
		statuses = append(statuses, code)
	}
	return statuses
}

// TestLoginBoundsConcurrentPasswordChecks runs in a synctest bubble, so
// synctest.Wait returns only once every login goroutine is durably blocked:
// inside checkPassword waiting for release, or waiting for a semaphore slot.
func TestLoginBoundsConcurrentPasswordChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handlers := newLoginHandlers(config.Config{SessionSecret: []byte(strings.Repeat("s", 32))})
		const requests = maxConcurrentChecks + 3
		check := newBlockingCheck(requests)
		handlers.checkPassword = check.check
		statuses := loginFromManyClients(t, handlers, requests, func() {
			if got := len(check.entered); got != maxConcurrentChecks {
				t.Errorf("password checks running at once = %d, want %d", got, maxConcurrentChecks)
			}
			close(check.release)
		})
		if got := check.peak.Load(); got != maxConcurrentChecks {
			t.Errorf("peak concurrent checks = %d, want %d", got, maxConcurrentChecks)
		}
		for _, code := range statuses {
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
