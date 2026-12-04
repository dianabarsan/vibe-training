package auth_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/auth"
)

func TestWriteHash(t *testing.T) {
	tests := []struct {
		name  string
		input string
		plain string
	}{
		{"line with newline", "secret\n", "secret"},
		{"line with Windows newline", "secret\r\n", "secret"},
		{"line without newline, as from echo -n", "secret", "secret"},
		{"only the first line is used", "secret\nignored\n", "secret"},
		{"spaces inside the password are kept", "a b c\n", "a b c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer

			if err := auth.WriteHash(strings.NewReader(tt.input), &out); err != nil {
				t.Fatalf("WriteHash: %v", err)
			}

			hash := strings.TrimSuffix(out.String(), "\n")
			if !auth.CheckPassword(hash, tt.plain) {
				t.Errorf("output %q does not match password %q", hash, tt.plain)
			}
		})
	}
}

func TestWriteHashRejects(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"empty input", ""},
		{"empty line", "\n"},
		{"password over the bcrypt limit", strings.Repeat("a", 73) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer

			if err := auth.WriteHash(strings.NewReader(tt.input), &out); err == nil {
				t.Error("WriteHash returned no error")
			}
			if out.Len() != 0 {
				t.Errorf("wrote %q despite the error", out.String())
			}
		})
	}
}
