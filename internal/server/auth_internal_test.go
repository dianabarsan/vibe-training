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
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
)

// noThirdCheckWait is how long the test waits to be sure no extra password
// check starts while the semaphore is full.
const noThirdCheckWait = 50 * time.Millisecond

func internalLoginRequest(ctx context.Context, remoteAddr string) *http.Request {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/login", strings.NewReader(`{"password":"pw"}`))
	req.RemoteAddr = remoteAddr
	return req
}

func TestLoginBoundsConcurrentPasswordChecks(t *testing.T) {
	l := newLoginHandlers(config.Config{SessionSecret: []byte(strings.Repeat("s", 32))})
	var running, peak atomic.Int32
	entered := make(chan struct{}, 10)
	release := make(chan struct{})
	l.checkPassword = func(_, _ string) bool {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		running.Add(-1)
		return false
	}

	const requests = maxConcurrentChecks + 3
	codes := make(chan int, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			// A different client each time, so the rate limiter lets all through.
			l.login(rec, internalLoginRequest(t.Context(), fmt.Sprintf("10.0.0.%d:1", i)))
			codes <- rec.Code
		})
	}
	for range maxConcurrentChecks {
		<-entered
	}
	select {
	case <-entered:
		t.Errorf("more than %d password checks ran at once", maxConcurrentChecks)
	case <-time.After(noThirdCheckWait):
	}
	close(release)
	wg.Wait()
	close(codes)

	if got := peak.Load(); got != maxConcurrentChecks {
		t.Errorf("peak concurrent checks = %d, want %d", got, maxConcurrentChecks)
	}
	for code := range codes {
		if code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", code)
		}
	}
}

func TestLoginCancelledWhileWaitingSkipsCheck(t *testing.T) {
	l := newLoginHandlers(config.Config{SessionSecret: []byte(strings.Repeat("s", 32))})
	var checked atomic.Bool
	l.checkPassword = func(_, _ string) bool {
		checked.Store(true)
		return true
	}
	for range maxConcurrentChecks {
		l.checks <- struct{}{} // every slot busy
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	rec := httptest.NewRecorder()
	l.login(rec, internalLoginRequest(ctx, "10.0.0.1:1"))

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
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return true
		}
	}
	return false
}
