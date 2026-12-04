// Package config reads the app's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	defaultPort          = "47813"
	defaultDatabasePath  = "data/vibe-training.db"
	minSessionSecretSize = 32
)

// Config holds every per-copy setting. Its secret fields must never be logged
// or sent to the browser.
type Config struct {
	Port          string
	PasswordHash  string
	SessionSecret []byte
	CookieSecure  bool
	OnFly         bool
	// GarminAPIKey is a secret. Empty means Garmin is not connected.
	GarminAPIKey string
	DatabasePath string
	// Location is the zone used for calendar days; the server's local zone
	// unless TZ names another one.
	Location *time.Location
}

// Load reads the settings through getenv (os.Getenv in production). It reports
// every problem at once, so a new user can fix all settings in one go.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Port:          getenv("PORT"),
		PasswordHash:  getenv("APP_PASSWORD_HASH"),
		SessionSecret: []byte(getenv("SESSION_SECRET")),
		CookieSecure:  true,
		OnFly:         getenv("FLY_APP_NAME") != "",
		GarminAPIKey:  getenv("GARMIN_API_KEY"),
		DatabasePath:  getenv("DATABASE_PATH"),
		Location:      time.Local,
	}
	var errs []error

	if c.Port == "" {
		c.Port = defaultPort
	}
	if c.DatabasePath == "" {
		c.DatabasePath = defaultDatabasePath
	}
	if name := strings.TrimPrefix(getenv("TZ"), ":"); name != "" {
		loc, err := time.LoadLocation(name)
		if err != nil {
			errs = append(errs, fmt.Errorf("TZ must be an IANA time zone name such as Europe/Bucharest: %w", err))
		} else {
			c.Location = loc
		}
	}
	if c.PasswordHash == "" {
		errs = append(errs, errors.New("APP_PASSWORD_HASH is required"))
	} else if _, err := bcrypt.Cost([]byte(c.PasswordHash)); err != nil {
		// A broken hash would let the app start and then refuse every password.
		errs = append(errs, fmt.Errorf("APP_PASSWORD_HASH is not a bcrypt hash (make one with hash-password): %w", err))
	}
	if len(c.SessionSecret) < minSessionSecretSize {
		errs = append(errs, fmt.Errorf("SESSION_SECRET is required and must be at least %d bytes", minSessionSecretSize))
	}
	if v := getenv("COOKIE_SECURE"); v != "" {
		secure, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("COOKIE_SECURE must be true or false: %w", err))
		} else {
			c.CookieSecure = secure
		}
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}
