package auth

import (
	"strings"
	"testing"
)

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
