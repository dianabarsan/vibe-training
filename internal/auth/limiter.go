package auth

import (
	"sync"
	"time"
)

// Limiter blocks a key after too many attempts inside a sliding window. It
// lives in memory, so a restart clears it; that is fine for one user.
type Limiter struct {
	mutex    sync.Mutex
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
func (limiter *Limiter) Try(key string) bool {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	limiter.sweep()
	recent := limiter.recent(key)
	if len(recent) >= limiter.max {
		return false
	}
	limiter.attempts[key] = append(recent, limiter.now())
	return true
}

// Reset forgets the attempts of key, for example after a successful login.
func (limiter *Limiter) Reset(key string) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	delete(limiter.attempts, key)
}

// recent drops the attempts of key that left the window and returns the rest.
// The caller must hold limiter.mutex. Keys with no attempts left are deleted.
func (limiter *Limiter) recent(key string) []time.Time {
	cutoff := limiter.now().Add(-limiter.window)
	kept := limiter.attempts[key][:0]
	for _, at := range limiter.attempts[key] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(limiter.attempts, key)
		return nil
	}
	limiter.attempts[key] = kept
	return kept
}

// sweep deletes every key whose attempts have all left the window, so addresses
// that tried once and never came back do not stay in memory. Running it on each
// Try keeps the map bounded by the attempts of the last window. The caller must
// hold limiter.mutex.
func (limiter *Limiter) sweep() {
	for key := range limiter.attempts {
		limiter.recent(key)
	}
}
