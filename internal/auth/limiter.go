package auth

import (
	"sync"
	"time"
)

// Limiter blocks a key after too many attempts inside a sliding window. It
// lives in memory, so a restart clears it; that is fine for one user.
type Limiter struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	now      func() time.Time
	attempts map[string][]time.Time
}

// NewLimiter allows maxAttempts attempts per key within window, measured by now.
func NewLimiter(maxAttempts int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: maxAttempts, window: window, now: now, attempts: make(map[string][]time.Time)}
}

// Try counts a login attempt for key and reports whether it may go ahead. The
// check and the count happen under one lock, so parallel requests cannot all
// slip past the limit before the first one is counted. A refused attempt is
// not counted, so it does not extend the block.
func (l *Limiter) Try(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	recent := l.recent(key)
	if len(recent) >= l.max {
		return false
	}
	l.attempts[key] = append(recent, l.now())
	return true
}

// Reset forgets the attempts of key, for example after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// recent drops the failures of key that left the window and returns the rest.
// The caller must hold l.mu. Keys with no failures left are deleted.
func (l *Limiter) recent(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	kept := l.attempts[key][:0]
	for _, at := range l.attempts[key] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(l.attempts, key)
		return nil
	}
	l.attempts[key] = kept
	return kept
}

// sweep deletes every key whose failures have all left the window, so addresses
// that failed once and never came back do not stay in memory. Running it on each
// Fail keeps the map bounded by the failures of the last window. The caller must
// hold l.mu.
func (l *Limiter) sweep() {
	for key := range l.attempts {
		l.recent(key)
	}
}
