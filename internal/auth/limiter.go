package auth

import (
	"sync"
	"time"
)

// Limiter blocks a key after too many failures inside a sliding window. It
// lives in memory, so a restart clears it; that is fine for one user.
type Limiter struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	now      func() time.Time
	failures map[string][]time.Time
}

// NewLimiter allows maxFailures failures per key within window, measured by now.
func NewLimiter(maxFailures int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: maxFailures, window: window, now: now, failures: make(map[string][]time.Time)}
}

// Allowed reports whether key may try to log in.
func (l *Limiter) Allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(key)) < l.max
}

// Fail records a failed login for key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	l.failures[key] = append(l.recent(key), l.now())
}

// Reset forgets the failures of key, for example after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// recent drops the failures of key that left the window and returns the rest.
// The caller must hold l.mu. Keys with no failures left are deleted.
func (l *Limiter) recent(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	kept := l.failures[key][:0]
	for _, at := range l.failures[key] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = kept
	return kept
}

// sweep deletes every key whose failures have all left the window, so addresses
// that failed once and never came back do not stay in memory. Running it on each
// Fail keeps the map bounded by the failures of the last window. The caller must
// hold l.mu.
func (l *Limiter) sweep() {
	for key := range l.failures {
		l.recent(key)
	}
}
