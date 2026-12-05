package auth

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax {
		if !l.Try("ip1") {
			t.Fatal("ip1 refused before the limit")
		}
	}
	if l.Try("ip1") {
		t.Error("ip1 allowed one attempt past the limit")
	}
	if !l.Try("ip2") {
		t.Error("ip2 blocked by attempts of ip1")
	}

	clock.Advance(testWindow)
	if !l.Try("ip1") {
		t.Error("ip1 still blocked after the window passed")
	}
}

func TestLimiterRefusedAttemptsAreNotCounted(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)
	for range testMax {
		l.Try("ip1")
	}

	clock.Advance(testWindow - time.Second)
	for range testMax {
		l.Try("ip1") // refused, must not push the block further out
	}
	clock.Advance(time.Second)

	if !l.Try("ip1") {
		t.Error("ip1 still blocked: refused attempts extended the window")
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	l.Try("ip1")
	clock.Advance(testWindow / 2)
	for range testMax - 1 {
		l.Try("ip1")
	}
	if l.Try("ip1") {
		t.Fatal("ip1 allowed at the limit")
	}

	// The first attempt is now out of the window, the other four are not.
	clock.Advance(testWindow / 2)
	if !l.Try("ip1") {
		t.Error("ip1 still blocked after the oldest attempt left the window")
	}
	if l.Try("ip1") {
		t.Error("ip1 allowed more than the limit after the window slid")
	}
}

func TestLimiterForgetsIdleKeys(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	l.Try("a")
	clock.Advance(testWindow)
	l.Try("b")

	if _, ok := l.attempts["a"]; ok {
		t.Error("key a is still stored after its attempts left the window")
	}
	if len(l.attempts) != 1 {
		t.Errorf("stored keys = %d, want 1", len(l.attempts))
	}
}

func TestLimiterReset(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax {
		l.Try("ip1")
	}
	l.Reset("ip1")

	if !l.Try("ip1") {
		t.Error("ip1 still blocked after Reset")
	}
	l.Reset("never-seen")
}

func TestLimiterConcurrent(t *testing.T) {
	const callers = 20
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			if l.Try("ip1") {
				allowed.Add(1)
			}
			l.Reset("ip2")
		})
	}
	wg.Wait()

	if got := allowed.Load(); got != testMax {
		t.Errorf("allowed = %d of %d parallel attempts, want %d", got, callers, testMax)
	}
}
