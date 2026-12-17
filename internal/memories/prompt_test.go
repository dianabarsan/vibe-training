package memories_test

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/memories"
)

func TestPromptLines(t *testing.T) {
	block := memories.Memory{Key: "goal", Source: memories.SourceBlock, Text: "Half marathon", Date: "2026-04-12 00:00:00", Approx: true}
	note := memories.Memory{
		Key: "easy_target", Type: memories.TypeCoachNote, Source: memories.SourceChat,
		Text: "Easy pace 6:00/km", Reason: "HR falling", Date: "2026-11-20 19:05:42",
	}
	fact := memories.Memory{Key: "shoes", Type: memories.TypeFact, Source: memories.SourceChat, Text: "Prefers 4 mm drop"}

	tests := []struct {
		name    string
		entries []memories.Memory
		want    string
	}{
		{"none", nil, ""},
		{
			"both groups",
			[]memories.Memory{block, note, fact},
			"Memory:\nAbout me (from my block):\n- goal: Half marathon (since 2026-04-12 00:00:00, approx)\n" +
				"From chats:\n- easy_target (coach note): Easy pace 6:00/km. Reason: HR falling (since 2026-11-20 19:05:42)\n" +
				"- shoes (fact): Prefers 4 mm drop",
		},
		{"only chats", []memories.Memory{fact}, "Memory:\nFrom chats:\n- shoes (fact): Prefers 4 mm drop"},
		{"only block", []memories.Memory{block}, "Memory:\nAbout me (from my block):\n- goal: Half marathon (since 2026-04-12 00:00:00, approx)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := memories.PromptLines(test.entries); got != test.want {
				t.Errorf("PromptLines =\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}
