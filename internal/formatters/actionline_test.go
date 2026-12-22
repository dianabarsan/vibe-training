package formatters_test

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/formatters"
)

func TestActionLine(t *testing.T) {
	tests := []struct {
		name, toolName, toolArgs, want string
	}{
		{
			"a range",
			"get_sleep",
			`{"from": "2026-12-01", "to": "2026-12-08"}`,
			"get_sleep 2026-12-01 – 2026-12-08",
		},
		{"an id and full", "get_activity", `{"id": 123, "full": true}`, "get_activity 123 (full)"},
		{"full false is left out", "get_activity", `{"id": 123, "full": false}`, "get_activity 123"},
		{
			"a range and a type",
			"list_activities",
			`{"from": "2026-11-01", "to": "2026-11-30", "type": "running"}`,
			"list_activities 2026-11-01 – 2026-11-30 running",
		},
		{"only from", "get_hrv", `{"from": "2026-12-01"}`, "get_hrv 2026-12-01"},
		{"no arguments", "get_vo2max", `{}`, "get_vo2max"},
		{
			"remember shows what was saved",
			"remember",
			`{"type": "coach_note", "key": "easy_target", "text": "Easy pace 6:00/km", "reason": "HR falling"}`,
			"Saved easy_target: Easy pace 6:00/km",
		},
		{
			"forget shows the reason",
			"forget",
			`{"key": "easy_target", "reason": "changed plan"}`,
			"Forgot easy_target: changed plan",
		},
		{"remember without key and text", "remember", `{"type": "fact"}`, "remember"},
		{"forget with bad JSON", "forget", "not json", "forget"},
		{"bad JSON", "get_sleep", "not json", "get_sleep"},
		{"a JSON array", "get_sleep", "[1, 2]", "get_sleep"},
		{"wrong value types", "get_activity", `{"id": "x", "type": 5}`, "get_activity"},
		{"search with only a query", "search_past", `{"query": "ankle pain"}`, `search_past "ankle pain"`},
		{
			"search with type and dates",
			"search_past",
			`{"query": "ankle pain", "type": "user_message", "from": "2026-10-01", "to": "2026-11-30"}`,
			`search_past "ankle pain" user_message 2026-10-01 – 2026-11-30`,
		},
		{"search without a query", "search_past", `{}`, "search_past"},
		{"get_chat", "get_chat", `{"id": 7}`, "get_chat 7"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := formatters.ActionLine(test.toolName, test.toolArgs); got != test.want {
				t.Errorf("ActionLine(%s, %s) = %q, want %q", test.toolName, test.toolArgs, got, test.want)
			}
		})
	}
}
