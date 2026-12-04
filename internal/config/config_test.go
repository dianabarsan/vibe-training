package config_test

import (
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/config"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"APP_PASSWORD_HASH": "$2a$10$abcdefghijklmnopqrstuuJ0x1rWg1fH3yV2b3zqv8m0e3wq6h3e2",
		"SESSION_SECRET":    strings.Repeat("s", 32),
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != "47813" {
		t.Errorf("Port = %q, want 47813", c.Port)
	}
	if !c.CookieSecure {
		t.Error("CookieSecure = false, want true by default")
	}
	if c.OnFly {
		t.Error("OnFly = true, want false")
	}
	if c.PasswordHash != validEnv()["APP_PASSWORD_HASH"] {
		t.Error("PasswordHash not read from APP_PASSWORD_HASH")
	}
	if string(c.SessionSecret) != validEnv()["SESSION_SECRET"] {
		t.Error("SessionSecret not read from SESSION_SECRET")
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string]string)
		want   []string
	}{
		{"missing password hash", func(m map[string]string) { delete(m, "APP_PASSWORD_HASH") }, []string{"APP_PASSWORD_HASH"}},
		{"password hash that is not bcrypt", func(m map[string]string) { m["APP_PASSWORD_HASH"] = "not-a-hash" }, []string{"APP_PASSWORD_HASH", "bcrypt"}},
		{"password hash wrapped in quotes", func(m map[string]string) {
			m["APP_PASSWORD_HASH"] = "'" + m["APP_PASSWORD_HASH"] + "'"
		}, []string{"APP_PASSWORD_HASH", "bcrypt"}},
		{"bad password hash reported with other problems", func(m map[string]string) {
			m["APP_PASSWORD_HASH"] = "not-a-hash"
			m["COOKIE_SECURE"] = "nonsense"
		}, []string{"APP_PASSWORD_HASH", "COOKIE_SECURE"}},
		{"missing session secret", func(m map[string]string) { delete(m, "SESSION_SECRET") }, []string{"SESSION_SECRET"}},
		{"session secret one byte short", func(m map[string]string) { m["SESSION_SECRET"] = strings.Repeat("s", 31) }, []string{"SESSION_SECRET", "32"}},
		{"cookie secure not a bool", func(m map[string]string) { m["COOKIE_SECURE"] = "nonsense" }, []string{"COOKIE_SECURE"}},
		{"all problems reported together", func(m map[string]string) {
			clear(m)
			m["COOKIE_SECURE"] = "nonsense"
		}, []string{"APP_PASSWORD_HASH", "SESSION_SECRET", "COOKIE_SECURE"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validEnv()
			tt.mutate(m)
			_, err := config.Load(env(m))
			if err == nil {
				t.Fatal("Load returned no error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestLoadSessionSecretExactlyMinimum(t *testing.T) {
	m := validEnv()
	m["SESSION_SECRET"] = strings.Repeat("s", 32)
	if _, err := config.Load(env(m)); err != nil {
		t.Fatalf("32-byte secret rejected: %v", err)
	}
}

func TestLoadCookieSecureFalse(t *testing.T) {
	m := validEnv()
	m["COOKIE_SECURE"] = "false"
	c, err := config.Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.CookieSecure {
		t.Error("CookieSecure = true, want false")
	}
}

func TestLoadOnFly(t *testing.T) {
	m := validEnv()
	m["FLY_APP_NAME"] = "x"
	m["PORT"] = "9000"
	c, err := config.Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.OnFly {
		t.Error("OnFly = false, want true")
	}
	if c.Port != "9000" {
		t.Errorf("Port = %q, want 9000", c.Port)
	}
}
