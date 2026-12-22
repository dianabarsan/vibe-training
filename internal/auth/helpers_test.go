package auth

import (
	"strings"
	"sync"
	"time"
)

const (
	testTTL    = 30 * 24 * time.Hour
	testWindow = 15 * time.Minute
	testMax    = 5
	testHash   = "hash-a"
)

// fakeClock is a hand-moved clock, so tests never sleep.
type fakeClock struct {
	mutex sync.Mutex
	cur   time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{cur: time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)}
}

func (clock *fakeClock) Now() time.Time {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()
	return clock.cur
}

func (clock *fakeClock) Advance(duration time.Duration) {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()
	clock.cur = clock.cur.Add(duration)
}

func testSecret(fill byte) []byte {
	return []byte(strings.Repeat(string(fill), 32))
}
