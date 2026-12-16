package llmtools_test

import (
	"errors"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	failure, ok := errors.AsType[*llmtools.Error](err)
	if !ok || failure.Code != code {
		t.Errorf("error = %v, want code %q", err, code)
	}
}

func TestDecodeArguments(t *testing.T) {
	var target struct {
		ID int `json:"id"`
	}
	if err := llmtools.DecodeArguments(`{"id": 7}`, &target); err != nil || target.ID != 7 {
		t.Fatalf("DecodeArguments = %v, id %d", err, target.ID)
	}
	for name, arguments := range map[string]string{
		"not JSON":      `{"id": 7`,
		"unknown field": `{"id": 7, "extra": 1}`,
		"wrong type":    `{"id": "7"}`,
		"empty":         ``,
		"trailing data": `{"id": 7} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, llmtools.DecodeArguments(arguments, &target), llmtools.CodeBadArguments)
		})
	}
}

func TestCheckRange(t *testing.T) {
	got, err := llmtools.CheckRange("2024-01-01", "2024-12-31") // 366 days, a leap year
	if err != nil || got != (llmtools.DayRange{From: "2024-01-01", To: "2024-12-31"}) {
		t.Fatalf("CheckRange = %+v, %v", got, err)
	}
	for _, test := range []struct{ name, from, to, code string }{
		{"missing from", "", "2026-12-01", llmtools.CodeBadArguments},
		{"missing to", "2026-12-01", "", llmtools.CodeBadArguments},
		{"bad from", "2026-13-01", "2026-12-01", llmtools.CodeBadRange},
		{"bad to", "2026-12-01", "yesterday", llmtools.CodeBadRange},
		{"from after to", "2026-12-05", "2026-12-04", llmtools.CodeBadRange},
		{"367 days", "2024-01-01", "2025-01-01", llmtools.CodeBadRange},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := llmtools.CheckRange(test.from, test.to)
			wantCode(t, err, test.code)
		})
	}
}

// TestDateRule checks the date sentence every ranged tool's description
// shares; the tools' own definition tests take it as it is.
func TestDateRule(t *testing.T) {
	want := "`from` and `to` are local dates YYYY-MM-DD, both required and inclusive, at most 366 days, counting both ends."
	if llmtools.DateRule != want {
		t.Errorf("DateRule = %q, want %q", llmtools.DateRule, want)
	}
}
