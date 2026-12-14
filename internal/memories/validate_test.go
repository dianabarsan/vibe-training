package memories_test

import (
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/memories"
)

func TestCheckEntryValid(t *testing.T) {
	tests := []struct {
		name   string
		key    string
		date   string
		approx bool
		want   string
	}{
		{name: "day-only date gets midnight", key: "goal", date: "2026-03-01", want: "2026-03-01 00:00:00"},
		{name: "full date is kept", key: "goal_2", date: "2026-03-01 07:30:15", approx: true, want: "2026-03-01 07:30:15"},
		{name: "fractional seconds are dropped", key: "goal", date: "2026-03-01 07:30:15.5", want: "2026-03-01 07:30:15"},
		{name: "no date gives empty", key: "goal", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := memories.CheckEntry(test.key, "Run a marathon", test.date, test.approx)
			if err != nil {
				t.Fatalf("CheckEntry: %v", err)
			}
			if got != test.want {
				t.Errorf("date = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCheckEntryRejects(t *testing.T) {
	tests := []struct {
		name   string
		key    string
		text   string
		date   string
		approx bool
		want   string
	}{
		{
			name: "uppercase key",
			key:  "Ankle",
			text: "x",
			want: `key "Ankle" must be lowercase letters, digits and _, starting with a letter`,
		},
		{
			name: "key starting with a digit",
			key:  "1goal",
			text: "x",
			want: `key "1goal" must be lowercase letters, digits and _, starting with a letter`,
		},
		{
			name: "empty key",
			key:  "",
			text: "x",
			want: `key "" must be lowercase letters, digits and _, starting with a letter`,
		},
		{
			name: "long key",
			key:  strings.Repeat("a", 41),
			text: "x",
			want: "key is 41 characters, over 40",
		},
		{name: "empty text", key: "goal", text: "", want: "text is empty"},
		{name: "whitespace text", key: "goal", text: "   ", want: "text is empty"},
		{
			name: "long text",
			key:  "goal",
			text: strings.Repeat("a", 412),
			want: "text is 412 characters, over 300",
		},
		{
			name: "date in words",
			key:  "goal",
			text: "x",
			date: "12 March",
			want: `date "12 March" must be YYYY-MM-DD HH:MM:SS or YYYY-MM-DD`,
		},
		{
			name: "date that is not a real day",
			key:  "goal",
			text: "x",
			date: "2026-02-30",
			want: `date "2026-02-30" must be YYYY-MM-DD HH:MM:SS or YYYY-MM-DD`,
		},
		{name: "approx without date", key: "goal", text: "x", approx: true, want: "approx needs a date"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := memories.CheckEntry(test.key, test.text, test.date, test.approx)
			if err == nil || err.Error() != test.want {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestCheckEntryCountsCharacters(t *testing.T) {
	if _, err := memories.CheckEntry("goal", strings.Repeat("ă", 300), "", false); err != nil {
		t.Errorf("300 characters: %v", err)
	}
	if _, err := memories.CheckEntry("goal", strings.Repeat("ă", 301), "", false); err == nil {
		t.Error("301 characters passed")
	}
	if _, err := memories.CheckEntry(strings.Repeat("a", 40), "x", "", false); err != nil {
		t.Errorf("40-character key: %v", err)
	}
	if _, err := memories.CheckEntry(strings.Repeat("a", 41), "x", "", false); err == nil {
		t.Error("41-character key passed")
	}
}

func TestOneLine(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "lf", text: "a\nb", want: "a b"},
		{name: "crlf is one space", text: "a\r\nb", want: "a b"},
		{name: "cr", text: "a\rb", want: "a b"},
		{name: "no break", text: "a b", want: "a b"},
		{name: "outer spaces trimmed", text: "  a b \t", want: "a b"},
		{name: "trailing break trimmed", text: "a b\n", want: "a b"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := memories.OneLine(test.text); got != test.want {
				t.Errorf("OneLine(%q) = %q, want %q", test.text, got, test.want)
			}
		})
	}
}

func TestCheckReason(t *testing.T) {
	got, err := memories.CheckReason(" a\r\nb\n")
	if err != nil || got != "a b" {
		t.Errorf("CheckReason = %q, %v, want %q", got, err, "a b")
	}
	if _, err := memories.CheckReason(strings.Repeat("ă", 300)); err != nil {
		t.Errorf("300 characters: %v", err)
	}
	_, err = memories.CheckReason(strings.Repeat("ă", 301))
	if err == nil || err.Error() != "reason is 301 characters, over 300" {
		t.Errorf("301 characters: err = %v, want the reason message", err)
	}
}
