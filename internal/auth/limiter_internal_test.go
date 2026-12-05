package auth

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax {
		if !limiter.Try("ip1") {
			t.Fatal("ip1 refused before the limit")
		}
	}
	if limiter.Try("ip1") {
		t.Error("ip1 allowed one attempt past the limit")
	}
	if !limiter.Try("ip2") {
		t.Error("ip2 blocked by attempts of ip1")
	}

	clock.Advance(testWindow)
	if !limiter.Try("ip1") {
		t.Error("ip1 still blocked after the window passed")
	}
}

func TestLimiterRefusedAttemptsAreNotCounted(t *testing.T) {
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)
	for range testMax {
		limiter.Try("ip1")
	}

	clock.Advance(testWindow - time.Second)
	for range testMax {
		limiter.Try("ip1") // refused, must not push the block further out
	}
	clock.Advance(time.Second)

	if !limiter.Try("ip1") {
		t.Error("ip1 still blocked: refused attempts extended the window")
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)

	limiter.Try("ip1")
	clock.Advance(testWindow / 2)
	for range testMax - 1 {
		limiter.Try("ip1")
	}
	if limiter.Try("ip1") {
		t.Fatal("ip1 allowed at the limit")
	}

	// The first attempt is now out of the window, the other four are not.
	clock.Advance(testWindow / 2)
	if !limiter.Try("ip1") {
		t.Error("ip1 still blocked after the oldest attempt left the window")
	}
	if limiter.Try("ip1") {
		t.Error("ip1 allowed more than the limit after the window slid")
	}
}

func TestLimiterForgetsIdleKeys(t *testing.T) {
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)

	limiter.Try("a")
	clock.Advance(testWindow)
	limiter.Try("b")

	if _, ok := limiter.attempts["a"]; ok {
		t.Error("key a is still stored after its attempts left the window")
	}
	if len(limiter.attempts) != 1 {
		t.Errorf("stored keys = %d, want 1", len(limiter.attempts))
	}
}

func TestLimiterReset(t *testing.T) {
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax {
		limiter.Try("ip1")
	}
	limiter.Reset("ip1")

	if !limiter.Try("ip1") {
		t.Error("ip1 still blocked after Reset")
	}
	limiter.Reset("never-seen")
}

func TestLimiterConcurrent(t *testing.T) {
	const callers = 20
	clock := newFakeClock()
	limiter := NewLimiter(testMax, testWindow, clock.Now)

	var allowed atomic.Int32
	var workers sync.WaitGroup
	for range callers {
		workers.Go(func() {
			if limiter.Try("ip1") {
				allowed.Add(1)
			}
			limiter.Reset("ip2")
		})
	}
	workers.Wait()

	if got := allowed.Load(); got != testMax {
		t.Errorf("allowed = %d of %d parallel attempts, want %d", got, callers, testMax)
	}
}
