// Package memories holds the memory entry checks and the about-me split.
package memories

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxKeyChars is the longest entry key, in characters.
	MaxKeyChars = 40
	// MaxTextChars is the longest entry text, in characters.
	MaxTextChars = 300
)

var lineBreak = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// OneLine turns each line break in an entry's text into one space, so each
// entry is one line in the prompt, and trims the outer white space.
func OneLine(text string) string {
	return strings.TrimSpace(lineBreak.Replace(text))
}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// CheckEntry checks one entry from save_entries or remember and returns its date as stored:
// "YYYY-MM-DD HH:MM:SS", a day-only date with 00:00:00, "" when none.
// The messages are read by the model and the page.
func CheckEntry(key, text, date string, approx bool) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", fmt.Errorf("key %q must be lowercase letters, digits and _, starting with a letter", key)
	}
	if count := utf8.RuneCountInString(key); count > MaxKeyChars {
		return "", fmt.Errorf("key is %d characters, over %d", count, MaxKeyChars)
	}
	count := utf8.RuneCountInString(text)
	if strings.TrimSpace(text) == "" {
		return "", errors.New("text is empty")
	}
	if count > MaxTextChars {
		return "", fmt.Errorf("text is %d characters, over %d", count, MaxTextChars)
	}
	stored, err := checkDate(date)
	if err != nil {
		return "", err
	}
	if approx && stored == "" {
		return "", errors.New("approx needs a date")
	}
	return stored, nil
}

// CheckReason joins the line breaks of an entry's reason, trims it and
// checks its length. It returns the reason as stored.
func CheckReason(reason string) (string, error) {
	reason = OneLine(reason)
	if count := utf8.RuneCountInString(reason); count > MaxTextChars {
		return "", fmt.Errorf("reason is %d characters, over %d", count, MaxTextChars)
	}
	return reason, nil
}

func checkDate(date string) (string, error) {
	if date == "" {
		return "", nil
	}
	if moment, err := time.Parse(time.DateTime, date); err == nil {
		return moment.Format(time.DateTime), nil
	}
	if day, err := time.Parse(time.DateOnly, date); err == nil {
		return day.Format(time.DateTime), nil
	}
	return "", fmt.Errorf("date %q must be YYYY-MM-DD HH:MM:SS or YYYY-MM-DD", date)
}
