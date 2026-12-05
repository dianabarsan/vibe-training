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
	mu  sync.Mutex
	cur time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{cur: time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = c.cur.Add(d)
}

func testSecret(fill byte) []byte {
	return []byte(strings.Repeat(string(fill), 32))
}
