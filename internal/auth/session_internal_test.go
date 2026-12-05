package auth

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestSessionValid(t *testing.T) {
	clock := newFakeClock()
	s := NewSessions(testSecret('a'), testHash, testTTL, clock.Now)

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
			s := NewSessions(testSecret('a'), testHash, testTTL, clock.Now)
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
	s := NewSessions(testSecret('a'), testHash, testTTL, clock.Now)
	token, _ := s.Issue()

	flipped := []byte(token)
	flipped[0] = otherChar(flipped[0])
	payload, mac, _ := strings.Cut(token, ".")
	macBytes, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil {
		t.Fatalf("decode MAC: %v", err)
	}
	macBytes[0] ^= 1
	flippedMAC := payload + "." + base64.RawURLEncoding.EncodeToString(macBytes)

	tests := []struct {
		name  string
		token string
	}{
		{"changed payload is rejected", string(flipped)},
		{"changed signature is rejected", flippedMAC},
		{"altered padding bits are rejected", withAlteredPadding(t, token)},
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
	s := NewSessions(testSecret('a'), testHash, testTTL, clock.Now)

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

// withAlteredPadding changes the unused low bits of the token's last character,
// which a non-strict base64 decoder would ignore.
func withAlteredPadding(t *testing.T, token string) string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := token[len(token)-1]
	i := strings.IndexByte(alphabet, last)
	if i < 0 {
		t.Fatalf("last character %q is not base64url", last)
	}
	return token[:len(token)-1] + string(alphabet[i^1])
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
	a := NewSessions(testSecret('a'), testHash, testTTL, clock.Now)
	b := NewSessions(testSecret('b'), testHash, testTTL, clock.Now)

	token, _ := a.Issue()

	if b.Valid(token) {
		t.Error("token from secret A is valid under secret B")
	}
}

func TestSessionOtherPasswordHash(t *testing.T) {
	clock := newFakeClock()
	before := NewSessions(testSecret('a'), "hash-a", testTTL, clock.Now)
	after := NewSessions(testSecret('a'), "hash-b", testTTL, clock.Now)

	token, _ := before.Issue()

	if after.Valid(token) {
		t.Error("token issued under the old password hash is valid under the new one")
	}
	if !before.Valid(token) {
		t.Error("token is not valid under the hash it was issued with")
	}
}
