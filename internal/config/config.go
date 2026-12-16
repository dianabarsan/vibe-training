// Package config reads the app's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dianabarsan/garmin-training/garmin-connect"
	"golang.org/x/crypto/bcrypt"
)

const (
	defaultPort          = "47813"
	defaultDatabasePath  = "data/vibe-training.db"
	minSessionSecretSize = 32
	defaultLLMBaseURL    = "https://openrouter.ai/api/v1"
	defaultLLMModel      = "google/gemini-3.8-flash"
	// defaultEmbeddingModel is the model that turns text into vectors for search.
	defaultEmbeddingModel = "openai/text-embedding-3-small"
	// defaultSearchCutoff is the similarity (0 up to, not including, 1) a search hit must exceed.
	defaultSearchCutoff = "0.35"
)

// Config holds every per-copy setting. Its secret fields must never be logged
// or sent to the browser.
type Config struct {
	Port          string
	PasswordHash  string
	SessionSecret []byte
	CookieSecure  bool
	// GarminAPIKey is a secret. Empty means Garmin is not connected.
	GarminAPIKey string
	// GarminBaseURL is the Garmin Connect API address; always Garmin's own,
	// tests point it at a local fake.
	GarminBaseURL string
	DatabasePath  string
	LLMBaseURL    string
	// LLMAPIKey is a secret. Empty means the chat model is not connected.
	LLMAPIKey string
	LLMModel  string
	// EmbeddingModel is used on the same provider as the chat model.
	EmbeddingModel string
	// SearchCutoff is the similarity (0 up to, not including, 1) a search hit must exceed.
	SearchCutoff float64
	// Location is the zone used for calendar days; the server's local zone
	// unless TZ names another one.
	Location *time.Location
}

// Load reads the settings through getenv (os.Getenv in production). It reports
// every problem at once, so a new user can fix all settings in one go.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:           withDefault(getenv("PORT"), defaultPort),
		PasswordHash:   getenv("APP_PASSWORD_HASH"),
		SessionSecret:  []byte(getenv("SESSION_SECRET")),
		GarminAPIKey:   getenv("GARMIN_API_KEY"),
		GarminBaseURL:  garminconnect.DefaultBaseURL,
		DatabasePath:   withDefault(getenv("DATABASE_PATH"), defaultDatabasePath),
		LLMBaseURL:     withDefault(getenv("LLM_BASE_URL"), defaultLLMBaseURL),
		LLMAPIKey:      getenv("LLM_API_KEY"),
		LLMModel:       withDefault(getenv("LLM_MODEL"), defaultLLMModel),
		EmbeddingModel: withDefault(getenv("EMBEDDING_MODEL"), defaultEmbeddingModel),
	}
	var locErr, cookieErr, cutoffErr error
	cfg.Location, locErr = location(getenv("TZ"))
	cfg.CookieSecure, cookieErr = cookieSecure(getenv("COOKIE_SECURE"))
	cfg.SearchCutoff, cutoffErr = searchCutoff(withDefault(getenv("SEARCH_CUTOFF"), defaultSearchCutoff))
	err := errors.Join(locErr, checkPasswordHash(cfg.PasswordHash), checkSessionSecret(cfg.SessionSecret), cookieErr, cutoffErr)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// withDefault returns value, or fallback when value is empty.
func withDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// location returns the zone named by tz (a leading ":" is allowed, as in the
// TZ variable), or the server's local zone when tz is empty.
func location(tz string) (*time.Location, error) {
	name := strings.TrimPrefix(tz, ":")
	if name == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.Local, fmt.Errorf("TZ must be an IANA time zone name such as Europe/Bucharest: %w", err)
	}
	return loc, nil
}

// checkPasswordHash reports a missing or malformed bcrypt hash. A broken hash
// would let the app start and then refuse every password.
func checkPasswordHash(hash string) error {
	if hash == "" {
		return errors.New("APP_PASSWORD_HASH is required")
	}
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return fmt.Errorf("APP_PASSWORD_HASH is not a bcrypt hash (make one with hash-password): %w", err)
	}
	return nil
}

// checkSessionSecret reports a session secret that is too short to sign with.
func checkSessionSecret(secret []byte) error {
	if len(secret) < minSessionSecretSize {
		return fmt.Errorf("SESSION_SECRET is required and must be at least %d bytes", minSessionSecretSize)
	}
	return nil
}

// cookieSecure parses COOKIE_SECURE; cookies are Secure unless it says false.
func cookieSecure(value string) (bool, error) {
	if value == "" {
		return true, nil
	}
	secure, err := strconv.ParseBool(value)
	if err != nil {
		return true, fmt.Errorf("COOKIE_SECURE must be true or false: %w", err)
	}
	return secure, nil
}

// searchCutoff parses SEARCH_CUTOFF, a number from 0 up to, not including, 1.
func searchCutoff(value string) (float64, error) {
	cutoff, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(cutoff) || cutoff < 0 || cutoff >= 1 {
		return 0, fmt.Errorf("SEARCH_CUTOFF must be a number from 0 up to, but not including, 1, got %q", value)
	}
	return cutoff, nil
}
