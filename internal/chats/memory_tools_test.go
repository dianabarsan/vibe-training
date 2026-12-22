package chats_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const (
	coachArguments = `{"type":"coach_note","key":"easy_target","text":"Easy pace 6:00/km","reason":"HR falling"}`
	factArguments  = `{"type":"fact","key":"bench_default","text":"Bench press default 40 kg","date":"2026-11-02 18:20:11"}`
)

// addChatEntry stores a chat entry directly.
func addChatEntry(t *testing.T, database *db.DB, entry memories.Memory) {
	t.Helper()
	entry.Source = memories.SourceChat
	if entry.Type == "" {
		entry.Type = memories.TypeFact
	}
	chatRow, _, err := chats.CreateChat(
		t.Context(), database,
		"entry",
		chats.Message{Role: "user", Content: "hi", Turn: 1, CreatedAt: testNow},
	)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	_, err = chats.AddMessageWithMemory(
		t.Context(), database,
		chats.Message{ChatID: chatRow.ID, Role: "tool", ToolName: "remember", Turn: 1, Round: 1, CreatedAt: testNow},
		memories.Change{Remember: &entry},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
}

func TestAboutMeHistoryCutNote(t *testing.T) {
	tools, database := newTools(t)
	const stored = 20
	for index := range stored {
		moment := time.Date(2026, 1, 1+index, 8, 0, 0, 0, time.UTC)
		if _, err := memories.AddAboutMe(t.Context(), database, strings.Repeat("about me ", 200), moment); err != nil {
			t.Fatalf("AddAboutMe: %v", err)
		}
	}

	result := tools.Run(t.Context(), 0, "get_about_me_history", `{}`)

	if result.ErrCode != "truncated" {
		t.Fatalf("code = %q, want truncated", result.ErrCode)
	}
	if body := decode(t, result.Content); body["note"] != "result cut; older versions left out" {
		t.Errorf("note = %v", body["note"])
	}
	wantMessage := fmt.Sprintf(
		"result cut to the newest %d of %d items; older versions left out",
		len(items(t, decode(t, result.Content), "versions")),
		stored,
	)
	if result.ErrMessage != wantMessage {
		t.Errorf("message = %q, want %q", result.ErrMessage, wantMessage)
	}
}

func TestMemoryToolsOffered(t *testing.T) {
	tools, _ := newTools(t)

	definitions := tools.Definitions()
	var names []string
	for _, definition := range definitions {
		names = append(names, definition.Name)
	}
	if len(names) != 11 || names[6] != "remember" || names[7] != "forget" || names[8] != "get_about_me_history" {
		t.Errorf("tools = %v, want the six data tools then remember, forget, get_about_me_history", names)
	}
}

func TestRememberRowLinksEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "remember", coachArguments)},
			step{reply: answer("saved")},
		)

		started := harness.start(t, "my easy pace is 6:00")

		entries, err := memories.GetMemories(t.Context(), harness.database)
		if err != nil || len(entries) != 1 {
			t.Fatalf("GetMemories = %v, %v; want one", entries, err)
		}
		var toolRow chats.Message
		for _, row := range harness.rows(t, started.ID) {
			if row.Role == "tool" {
				toolRow = row
			}
		}
		if toolRow.ID == 0 || entries[0].MessageID != toolRow.ID || entries[0].Text != "Easy pace 6:00/km" {
			t.Errorf("entry = %+v, tool row = %d; want the entry linked to the tool row", entries[0], toolRow.ID)
		}
		if toolRow.IsError {
			t.Errorf("tool row = %+v, want no error", toolRow)
		}
	})
}

func TestFailedRememberSavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "remember", `{"type":"coach_note","key":"easy_target","text":"x"}`)},
			step{reply: answer("sorry")},
		)

		started := harness.start(t, "remember this")

		entries, err := memories.GetMemories(t.Context(), harness.database)
		if err != nil || len(entries) != 0 {
			t.Errorf("GetMemories = %v, %v; want none", entries, err)
		}
		if got := harness.errorsOf(t, "tool"); len(got) != 1 || got[0].Code != "bad_arguments" {
			t.Errorf("tool errors = %+v, want one bad_arguments", got)
		}
		for _, row := range harness.rows(t, started.ID) {
			if row.Role == "tool" && !row.IsError {
				t.Errorf("tool row = %+v, want an error row", row)
			}
		}
	})
}

func TestForgetArchivesWithToolRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "forget", `{"key":"bench_default","reason":"changed gyms"}`)},
			step{reply: answer("done")},
		)
		addChatEntry(t, harness.database, memories.Memory{Key: "bench_default", Text: "Bench 40 kg"})

		harness.start(t, "forget my bench")

		entries, err := memories.GetMemories(t.Context(), harness.database)
		if err != nil || len(entries) != 0 {
			t.Errorf("GetMemories = %v, %v; want none left", entries, err)
		}
	})
}

func TestTwoRemembersOnOneKeyInOneRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		twice := llmconnector.Reply{
			ToolCalls: []llmconnector.ToolCall{
				{ID: "call_1", Name: "remember", Arguments: `{"type":"fact","key":"shoes","text":"Prefers 4 mm drop"}`},
				{ID: "call_2", Name: "remember", Arguments: `{"type":"fact","key":"shoes","text":"Prefers 8 mm drop"}`},
			},
			Model: "test-model",
		}
		harness := newHarness(
			t,
			step{reply: twice},
			step{reply: answer("ok")},
		)

		started := harness.start(t, "shoes")

		var results []map[string]any
		for _, row := range harness.rows(t, started.ID) {
			if row.Role == "tool" {
				results = append(results, decode(t, row.Content))
			}
		}
		if len(results) != 2 {
			t.Fatalf("tool results = %v, want 2", results)
		}
		if _, found := results[0]["replaced"]; found {
			t.Errorf("first result = %v, want no replaced", results[0])
		}
		wantValues(t, results[1], map[string]any{"saved": "shoes", "replaced": "Prefers 4 mm drop"})
		entries, err := memories.GetMemories(t.Context(), harness.database)
		if err != nil || len(entries) != 1 || entries[0].Text != "Prefers 8 mm drop" {
			t.Errorf("GetMemories = %v, %v; want only the second text", entries, err)
		}
	})
}

func TestMemoryReadAgainEachCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "remember", factArguments)},
			step{reply: answer("saved")},
		)

		harness.start(t, "bench is 40")

		calls := harness.model.calls()
		if len(calls) != 2 {
			t.Fatalf("model calls = %d, want 2", len(calls))
		}
		if strings.Contains(calls[0][0].Content, "bench_default") || !strings.Contains(calls[1][0].Content, "- bench_default (fact): Bench press default 40 kg (since 2026-11-02 18:20:11)") {
			t.Errorf(
				"prompts: first has the entry, or second lacks it:\n%s\n---\n%s",
				calls[0][0].Content,
				calls[1][0].Content,
			)
		}
	})
}

// TestRememberSavesRowAndChangeTogether checks the remember tool row and its
// memory entry are saved in one transaction: when the
// entry can't be written, neither is kept.
func TestRememberSavesRowAndChangeTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "remember", coachArguments)},
			step{reply: answer("saved")},
		)
		if _, err := harness.database.SQL().ExecContext(
			t.Context(),
			"CREATE TRIGGER fail_insert_memories BEFORE INSERT ON memories BEGIN SELECT RAISE(ABORT, 'injected failure'); END",
		); err != nil {
			t.Fatalf("create trigger: %v", err)
		}

		started := harness.start(t, "my easy pace is 6:00")

		for _, row := range harness.rows(t, started.ID) {
			if row.Role == "tool" && row.ToolName == "remember" {
				t.Errorf("remember row saved without its entry: %+v", row)
			}
		}
		if entries, err := memories.GetMemories(t.Context(), harness.database); err != nil || len(entries) != 0 {
			t.Errorf("GetMemories = %v, %v; want none", entries, err)
		}
	})
}
