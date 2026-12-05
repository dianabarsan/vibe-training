package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

const (
	payloadVersion = "v1"
	partSeparator  = "."
	tokenParts     = 2
	unixBase       = 10
)

// Sessions issues and checks stateless session tokens signed with HMAC-SHA256.
// Nothing is stored on the server, so a restart keeps everyone logged in.
type Sessions struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewSessions returns a Sessions whose tokens live for ttl, measured by now.
// Tokens are signed with a key derived from secret and passwordHash, so
// changing either one invalidates every token issued before.
func NewSessions(secret []byte, passwordHash string, ttl time.Duration, now func() time.Time) *Sessions {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(passwordHash)) // hash.Hash.Write never returns an error.
	return &Sessions{key: mac.Sum(nil), ttl: ttl, now: now}
}

// Issue returns a new token and the time it expires.
func (sessions *Sessions) Issue() (token string, expires time.Time) {
	// Truncated so the returned time equals what the token stores (whole seconds).
	expires = sessions.now().Add(sessions.ttl).Truncate(time.Second)
	payload := payloadVersion + partSeparator + strconv.FormatInt(expires.Unix(), unixBase)
	return sessions.sign(payload), expires
}

// Valid reports whether token was signed with this key and has not expired.
// Decoding is strict, so each token has exactly one valid spelling.
// A token is expired from the exact second it was issued to expire.
func (sessions *Sessions) Valid(token string) bool {
	parts := strings.Split(token, partSeparator)
	if len(parts) != tokenParts {
		return false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return false
	}
	mac, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return false
	}
	if !hmac.Equal(mac, sessions.mac(payload)) {
		return false
	}
	expires, ok := parseExpiry(string(payload))
	return ok && sessions.now().Before(expires)
}

func (sessions *Sessions) sign(payload string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) +
		partSeparator +
		base64.RawURLEncoding.EncodeToString(sessions.mac([]byte(payload)))
}

func (sessions *Sessions) mac(payload []byte) []byte {
	mac := hmac.New(sha256.New, sessions.key)
	mac.Write(payload) // hash.Hash.Write never returns an error.
	return mac.Sum(nil)
}

// parseExpiry reads the expiry out of a payload of the form "v1.<unix seconds>".
func parseExpiry(payload string) (time.Time, bool) {
	version, unix, found := strings.Cut(payload, partSeparator)
	if !found || version != payloadVersion {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(unix, unixBase, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0), true
}
