package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
)

func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func validEnv() map[string]string {
	return map[string]string{
		"APP_PASSWORD_HASH": "$2a$10$abcdefghijklmnopqrstuuJ0x1rWg1fH3yV2b3zqv8m0e3wq6h3e2",
		"SESSION_SECRET":    strings.Repeat("s", 32),
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != "47813" {
		t.Errorf("Port = %q, want 47813", cfg.Port)
	}
	if !cfg.CookieSecure {
		t.Error("CookieSecure = false, want true by default")
	}
	if cfg.PasswordHash != validEnv()["APP_PASSWORD_HASH"] {
		t.Error("PasswordHash not read from APP_PASSWORD_HASH")
	}
	if string(cfg.SessionSecret) != validEnv()["SESSION_SECRET"] {
		t.Error("SessionSecret not read from SESSION_SECRET")
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string]string)
		want   []string
	}{
		{"missing password hash", func(vars map[string]string) { delete(vars, "APP_PASSWORD_HASH") }, []string{"APP_PASSWORD_HASH"}},
		{"password hash that is not bcrypt", func(vars map[string]string) { vars["APP_PASSWORD_HASH"] = "not-a-hash" }, []string{"APP_PASSWORD_HASH", "bcrypt"}},
		{
			"password hash wrapped in quotes",
			func(vars map[string]string) {
				vars["APP_PASSWORD_HASH"] = "'" + vars["APP_PASSWORD_HASH"] + "'"
			},
			[]string{"APP_PASSWORD_HASH", "bcrypt"},
		},
		{
			"bad password hash reported with other problems",
			func(vars map[string]string) {
				vars["APP_PASSWORD_HASH"] = "not-a-hash"
				vars["COOKIE_SECURE"] = "nonsense"
			},
			[]string{"APP_PASSWORD_HASH", "COOKIE_SECURE"},
		},
		{"missing session secret", func(vars map[string]string) { delete(vars, "SESSION_SECRET") }, []string{"SESSION_SECRET"}},
		{"session secret one byte short", func(vars map[string]string) { vars["SESSION_SECRET"] = strings.Repeat("s", 31) }, []string{"SESSION_SECRET", "32"}},
		{"cookie secure not a bool", func(vars map[string]string) { vars["COOKIE_SECURE"] = "nonsense" }, []string{"COOKIE_SECURE"}},
		{
			"all problems reported together",
			func(vars map[string]string) {
				clear(vars)
				vars["COOKIE_SECURE"] = "nonsense"
			},
			[]string{"APP_PASSWORD_HASH", "SESSION_SECRET", "COOKIE_SECURE"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			vars := validEnv()
			test.mutate(vars)
			_, err := config.Load(env(vars))
			if err == nil {
				t.Fatal("Load returned no error")
			}
			for _, wantVar := range test.want {
				if !strings.Contains(err.Error(), wantVar) {
					t.Errorf("error %q does not mention %q", err, wantVar)
				}
			}
		})
	}
}

func TestLoadSessionSecretExactlyMinimum(t *testing.T) {
	vars := validEnv()
	vars["SESSION_SECRET"] = strings.Repeat("s", 32)
	if _, err := config.Load(env(vars)); err != nil {
		t.Fatalf("32-byte secret rejected: %v", err)
	}
}

func TestLoadCookieSecureFalse(t *testing.T) {
	vars := validEnv()
	vars["COOKIE_SECURE"] = "false"
	cfg, err := config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CookieSecure {
		t.Error("CookieSecure = true, want false")
	}
}

func TestLoadIgnoresFlyAppName(t *testing.T) {
	vars := validEnv()
	vars["FLY_APP_NAME"] = "x"
	if _, err := config.Load(env(vars)); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestLoadPortOverride(t *testing.T) {
	vars := validEnv()
	vars["PORT"] = "9000"
	cfg, err := config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != "9000" {
		t.Errorf("Port = %q, want 9000", cfg.Port)
	}
}

func TestLoadGarminKeyOptional(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load without key: %v", err)
	}
	if cfg.GarminAPIKey != "" {
		t.Errorf("GarminAPIKey = %q, want empty", cfg.GarminAPIKey)
	}

	vars := validEnv()
	vars["GARMIN_API_KEY"] = "fake-key"
	cfg, err = config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load with key: %v", err)
	}
	if cfg.GarminAPIKey != "fake-key" {
		t.Errorf("GarminAPIKey = %q, want fake-key", cfg.GarminAPIKey)
	}
}

func TestLoadGarminBaseURLIsGarmins(t *testing.T) {
	vars := validEnv()
	vars["GARMIN_BASE_URL"] = "http://elsewhere"
	cfg, err := config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GarminBaseURL != "https://personal.connectapi.garmin.com" {
		t.Errorf("GarminBaseURL = %q, want Garmin's own address", cfg.GarminBaseURL)
	}
}

func TestLoadDatabasePathDefault(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabasePath != "data/vibe-training.db" {
		t.Errorf("DatabasePath = %q, want data/vibe-training.db", cfg.DatabasePath)
	}

	vars := validEnv()
	vars["DATABASE_PATH"] = "/x/y.db"
	cfg, err = config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabasePath != "/x/y.db" {
		t.Errorf("DatabasePath = %q, want /x/y.db", cfg.DatabasePath)
	}
}

func TestLoadTimeZone(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Location != time.Local {
		t.Errorf("Location = %v, want time.Local", cfg.Location)
	}

	vars := validEnv()
	vars["TZ"] = "Europe/Bucharest"
	cfg, err = config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Location.String() != "Europe/Bucharest" {
		t.Errorf("Location = %v, want Europe/Bucharest", cfg.Location)
	}

	vars["TZ"] = "Mars/Olympus"
	vars["COOKIE_SECURE"] = "nonsense"
	_, err = config.Load(env(vars))
	if err == nil || !strings.Contains(err.Error(), "TZ") || !strings.Contains(err.Error(), "COOKIE_SECURE") {
		t.Errorf("err = %v, want it to report TZ and COOKIE_SECURE", err)
	}
}

func TestLoadTimeZoneLeadingColon(t *testing.T) {
	vars := validEnv()
	vars["TZ"] = ":Europe/Bucharest"
	cfg, err := config.Load(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Location.String() != "Europe/Bucharest" {
		t.Errorf("Location = %v, want Europe/Bucharest", cfg.Location)
	}
}

func TestLoadLLMDefaults(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMBaseURL != "https://openrouter.ai/api/v1" {
		t.Errorf("LLMBaseURL = %q", cfg.LLMBaseURL)
	}
	if cfg.LLMModel != "google/gemini-3.8-flash" {
		t.Errorf("LLMModel = %q", cfg.LLMModel)
	}
	if cfg.LLMAPIKey != "" {
		t.Errorf("LLMAPIKey = %q, want empty (not connected)", cfg.LLMAPIKey)
	}
}

func TestLoadLLMOverrides(t *testing.T) {
	values := validEnv()
	values["LLM_BASE_URL"] = "http://localhost:1234/v1"
	values["LLM_API_KEY"] = "k"
	values["LLM_MODEL"] = "m"
	cfg, err := config.Load(env(values))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMBaseURL != "http://localhost:1234/v1" || cfg.LLMAPIKey != "k" || cfg.LLMModel != "m" {
		t.Errorf("LLM settings not read: %q %q %q", cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
	}
}

func TestLoadEmbeddingDefaults(t *testing.T) {
	cfg, err := config.Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EmbeddingModel != "openai/text-embedding-3-small" {
		t.Errorf("EmbeddingModel = %q", cfg.EmbeddingModel)
	}
	if cfg.SearchCutoff != 0.35 {
		t.Errorf("SearchCutoff = %v, want 0.35", cfg.SearchCutoff)
	}
}

func TestLoadSearchCutoff(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    float64
		wantErr bool
	}{
		{"valid number is read", "0.5", 0.5, false},
		{"zero is allowed", "0", 0, false},
		{"one is rejected", "1", 0, true},
		{"text is rejected", "abc", 0, true},
		{"above one is rejected", "1.5", 0, true},
		{"below zero is rejected", "-0.1", 0, true},
		{"not a number is rejected", "NaN", 0, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			vars := validEnv()
			vars["SEARCH_CUTOFF"] = test.value
			vars["EMBEDDING_MODEL"] = "other/model"
			cfg, err := config.Load(env(vars))
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "SEARCH_CUTOFF") {
					t.Fatalf("err = %v, want it to name SEARCH_CUTOFF", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.SearchCutoff != test.want || cfg.EmbeddingModel != "other/model" {
				t.Errorf("got cutoff %v model %q", cfg.SearchCutoff, cfg.EmbeddingModel)
			}
		})
	}
}
