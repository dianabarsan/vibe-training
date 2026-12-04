package auth

import (
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testTTL    = 30 * 24 * time.Hour
	testWindow = 15 * time.Minute
	testMax    = 5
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

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	tests := []struct {
		name  string
		hash  string
		plain string
		want  bool
	}{
		{"correct password is accepted", hash, "correct horse", true},
		{"wrong password is rejected", hash, "wrong", false},
		{"empty password is rejected", hash, "", false},
		{"malformed hash is rejected", "not-a-hash", "x", false},
		{"empty hash is rejected", "", "x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckPassword(tt.hash, tt.plain); got != tt.want {
				t.Errorf("CheckPassword() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHashPasswordTooLong(t *testing.T) {
	// bcrypt refuses inputs over 72 bytes; the error must surface, not be hidden.
	if _, err := HashPassword(strings.Repeat("a", 73)); err == nil {
		t.Error("HashPassword accepted a password over the bcrypt limit")
	}
}

func TestSessionValid(t *testing.T) {
	clock := newFakeClock()
	s := NewSessions(testSecret('a'), testTTL, clock.Now)

	token, expires := s.Issue()

	if !s.Valid(token) {
		t.Error("freshly issued token is not valid")
	}
	if want := clock.Now().Add(testTTL); !expires.Equal(want) {
		t.Errorf("expires = %v, want %v", expires, want)
	}
}

func TestSessionExpiry(t *testing.T) {
	tests := []struct {
		name    string
		advance time.Duration
		want    bool
	}{
		{"token one second before expiry is valid", testTTL - time.Second, true},
		{"token exactly at expiry is rejected", testTTL, false},
		{"token after expiry is rejected", testTTL + time.Second, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock()
			s := NewSessions(testSecret('a'), testTTL, clock.Now)
			token, _ := s.Issue()

			clock.Advance(tt.advance)

			if got := s.Valid(token); got != tt.want {
				t.Errorf("Valid() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSessionTampered(t *testing.T) {
	clock := newFakeClock()
	s := NewSessions(testSecret('a'), testTTL, clock.Now)
	token, _ := s.Issue()

	flipped := []byte(token)
	flipped[0] = otherChar(flipped[0])
	flippedMAC := []byte(token)
	flippedMAC[len(flippedMAC)-1] = otherChar(flippedMAC[len(flippedMAC)-1])

	tests := []struct {
		name  string
		token string
	}{
		{"changed payload is rejected", string(flipped)},
		{"changed signature is rejected", string(flippedMAC)},
		{"empty token is rejected", ""},
		{"garbage is rejected", "garbage"},
		{"three parts are rejected", "a.b.c"},
		{"empty parts are rejected", "."},
		{"payload without signature is rejected", token[:strings.Index(token, ".")+1]},
		{"invalid base64 is rejected", "!!!.???"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if s.Valid(tt.token) {
				t.Errorf("Valid(%q) = true, want false", tt.token)
			}
		})
	}
}

func TestSessionBadPayload(t *testing.T) {
	clock := newFakeClock()
	s := NewSessions(testSecret('a'), testTTL, clock.Now)

	tests := []struct {
		name    string
		payload string
	}{
		{"unknown version is rejected", "v2.9999999999"},
		{"non-numeric expiry is rejected", "v1.soon"},
		{"missing expiry is rejected", "v1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := s.sign(tt.payload)
			if s.Valid(token) {
				t.Errorf("Valid(%q) = true, want false", tt.payload)
			}
		})
	}
}

// otherChar returns a different base64url character than c.
func otherChar(c byte) byte {
	if c == 'A' {
		return 'B'
	}
	return 'A'
}

func TestSessionOtherSecret(t *testing.T) {
	clock := newFakeClock()
	a := NewSessions(testSecret('a'), testTTL, clock.Now)
	b := NewSessions(testSecret('b'), testTTL, clock.Now)

	token, _ := a.Issue()

	if b.Valid(token) {
		t.Error("token from secret A is valid under secret B")
	}
}

func TestLimiter(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax - 1 {
		l.Fail("ip1")
	}
	if !l.Allowed("ip1") {
		t.Fatal("ip1 blocked one failure before the limit")
	}

	l.Fail("ip1")
	if l.Allowed("ip1") {
		t.Error("ip1 allowed after reaching the limit")
	}
	if !l.Allowed("ip2") {
		t.Error("ip2 blocked by failures of ip1")
	}

	clock.Advance(testWindow)
	if !l.Allowed("ip1") {
		t.Error("ip1 still blocked after the window passed")
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	l.Fail("ip1")
	clock.Advance(testWindow / 2)
	for range testMax - 1 {
		l.Fail("ip1")
	}
	if l.Allowed("ip1") {
		t.Fatal("ip1 allowed at the limit")
	}

	// The first failure is now out of the window, the other four are not.
	clock.Advance(testWindow / 2)
	if !l.Allowed("ip1") {
		t.Error("ip1 still blocked after the oldest failure left the window")
	}
}

func TestLimiterReset(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	for range testMax {
		l.Fail("ip1")
	}
	l.Reset("ip1")

	if !l.Allowed("ip1") {
		t.Error("ip1 still blocked after Reset")
	}
	l.Reset("never-seen")
}

func TestLimiterConcurrent(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(testMax, testWindow, clock.Now)

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			l.Fail("ip1")
			l.Allowed("ip1")
			l.Reset("ip2")
		})
	}
	wg.Wait()

	if l.Allowed("ip1") {
		t.Error("ip1 allowed after 20 failures")
	}
}
