package chat_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

const (
	coachArguments = `{"kind":"coach_note","key":"easy_target","text":"Easy pace 6:00/km","reason":"HR falling"}`
	factArguments  = `{"kind":"fact","key":"bench_default","text":"Bench press default 40 kg","date":"2026-11-02 18:20:11"}`
)

// runMemoryTool runs name and returns the whole result.
func runMemoryTool(t *testing.T, tools *chat.Tools, name, arguments string) chat.ToolResult {
	t.Helper()
	result := tools.Run(t.Context(), 0, name, arguments)
	if result.ErrCode != "" {
		t.Fatalf("%s(%s): %s: %s", name, arguments, result.ErrCode, result.ErrMessage)
	}
	return result
}

// addChatEntry stores a chat entry directly.
func addChatEntry(t *testing.T, database *db.DB, entry db.Memory) {
	t.Helper()
	entry.Source = db.SourceChat
	if entry.Kind == "" {
		entry.Kind = db.KindFact
	}
	chatRow, _, err := database.CreateChat(
		t.Context(),
		"entry",
		db.Message{Role: "user", Content: "hi", Turn: 1, CreatedAt: testNow},
	)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	_, err = database.AddMessageWithMemory(
		t.Context(),
		db.Message{ChatID: chatRow.ID, Role: "tool", ToolName: "remember", Turn: 1, Round: 1, CreatedAt: testNow},
		db.MemoryChange{Remember: &entry},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
}

func TestRememberSavesEntry(t *testing.T) {
	tools, _ := newTools(t)

	result := runMemoryTool(t, tools, "remember", coachArguments)

	wantValues(t, decode(t, result.Content), map[string]any{"saved": "easy_target"})
	if _, found := decode(t, result.Content)["replaced"]; found {
		t.Errorf("a new key has replaced: %s", result.Content)
	}
	want := db.Memory{
		Key:    "easy_target",
		Kind:   db.KindCoachNote,
		Source: db.SourceChat,
		Text:   "Easy pace 6:00/km",
		Reason: "HR falling",
		Date:   "2026-12-09 07:44:00",
	}
	if result.Memory == nil || result.Memory.Remember == nil || *result.Memory.Remember != want {
		t.Fatalf("Memory = %+v, want a remember of %+v", result.Memory, want)
	}
	if result.Memory.Reason != "HR falling" || result.Memory.Forget != "" {
		t.Errorf("change = %+v, want reason HR falling and no forget", result.Memory)
	}
}

func TestRememberReplaced(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(
		t,
		database,
		db.Memory{Key: "easy_target", Kind: db.KindCoachNote, Text: "Easy pace 6:10/km", Reason: "old"},
	)

	result := runMemoryTool(t, tools, "remember", coachArguments)

	wantValues(t, decode(t, result.Content), map[string]any{"saved": "easy_target", "replaced": "Easy pace 6:10/km"})
}

func TestRememberKeepsGivenDate(t *testing.T) {
	tools, _ := newTools(t)

	result := runMemoryTool(
		t,
		tools,
		"remember",
		`{"kind":"fact","key":"injury","text":"Sore ankle","date":"2026-03-01","approx":true}`,
	)

	if got := result.Memory.Remember; got.Date != "2026-03-01 00:00:00" || !got.Approx {
		t.Errorf("entry = %+v, want 2026-03-01 00:00:00 approx", got)
	}
}

func TestRememberDefaultDateIsNow(t *testing.T) {
	tools, _ := newTools(t)

	result := runMemoryTool(t, tools, "remember", `{"kind":"fact","key":"bench_default","text":"Bench 40 kg"}`)

	if got := result.Memory.Remember; got.Date != testNow.In(testZone).Format(time.DateTime) || got.Approx {
		t.Errorf("entry = %+v, want %s, not approx", got, testNow.In(testZone).Format(time.DateTime))
	}
}

func TestRememberCoachNoteNeedsReason(t *testing.T) {
	tools, _ := newTools(t)

	runFailing(
		t,
		tools,
		"remember",
		`{"kind":"coach_note","key":"easy_target","text":"Easy pace 6:00/km"}`,
		"bad_arguments",
	)

	result := tools.Run(t.Context(), 0, "remember", `{"kind":"coach_note","key":"easy_target","text":"x"}`)
	if result.ErrMessage != "a coach_note needs a reason" || result.Memory != nil {
		t.Errorf("result = %+v, want the reason message and no change", result)
	}
}

func TestRememberBadKind(t *testing.T) {
	tools, _ := newTools(t)

	runFailing(t, tools, "remember", `{"kind":"opinion","key":"easy_target","text":"x"}`, "bad_arguments")
	runFailing(t, tools, "remember", `{"key":"easy_target","text":"x"}`, "bad_arguments")
}

func TestRememberBadEntry(t *testing.T) {
	tools, _ := newTools(t)

	result := tools.Run(t.Context(), 0, "remember", `{"kind":"fact","key":"Bad Key","text":"x"}`)

	if result.ErrCode != "bad_arguments" || result.ErrMessage != `key "Bad Key" must be lowercase letters, digits and _, starting with a letter` {
		t.Errorf("result = %+v, want bad_arguments with the CheckEntry message", result)
	}
	if result.Memory != nil {
		t.Errorf("Memory = %+v, want none", result.Memory)
	}
	runFailing(t, tools, "remember", `{"kind":"fact","key":"ok","text":"x","approx":true}`, "bad_arguments")
	runFailing(t, tools, "remember", `{"kind":"fact","key":"ok","text":"x","extra":1}`, "bad_arguments")
}

func TestForgetRemoves(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(t, database, db.Memory{Key: "bench_default", Text: "Bench 40 kg"})

	result := runMemoryTool(t, tools, "forget", `{"key":"bench_default","reason":"I changed gyms"}`)

	wantValues(t, decode(t, result.Content), map[string]any{"removed": "Bench 40 kg"})
	want := db.MemoryChange{Forget: "bench_default", Reason: "I changed gyms"}
	if result.Memory == nil || *result.Memory != want {
		t.Errorf("Memory = %+v, want %+v", result.Memory, want)
	}
}

func TestForgetBlockKey(t *testing.T) {
	tools, database := newTools(t)
	if _, err := database.AddAboutMe(t.Context(), "Goal: half", testNow); err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	newest, err := database.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	entries := []db.Memory{{Key: "goal", Kind: db.KindFact, Text: "Half marathon"}}
	if _, err := database.WriteSplit(
		t.Context(),
		newest.ID,
		entries,
	); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}

	result := tools.Run(t.Context(), 0, "forget", `{"key":"goal","reason":"done"}`)

	if result.ErrCode != "not_found" || result.ErrMessage != "goal is from your about-me block; only you can change it" {
		t.Errorf("result = %+v, want the block message", result)
	}
}

func TestForgetUnknownKey(t *testing.T) {
	tools, _ := newTools(t)

	result := tools.Run(t.Context(), 0, "forget", `{"key":"nothing","reason":"x"}`)

	if result.ErrCode != "not_found" || result.ErrMessage != "no memory entry nothing" || result.Memory != nil {
		t.Errorf("result = %+v, want not_found 'no memory entry nothing'", result)
	}
}

func TestForgetNeedsReason(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(t, database, db.Memory{Key: "bench_default", Text: "Bench 40 kg"})

	result := tools.Run(t.Context(), 0, "forget", `{"key":"bench_default","reason":" "}`)

	if result.ErrCode != "bad_arguments" || result.ErrMessage != "reason is required" {
		t.Errorf("result = %+v, want bad_arguments 'reason is required'", result)
	}
}

func TestAboutMeHistoryOldestFirst(t *testing.T) {
	tools, database := newTools(t)
	if _, err := database.AddAboutMe(t.Context(), "First", time.Date(2026, 11, 1, 8, 30, 0, 0, time.UTC)); err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	if _, err := database.AddAboutMe(t.Context(), "", time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC)); err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}

	versions := items(t, runTool(t, tools, "get_about_me_history", `{}`), "versions")

	if len(versions) != 2 {
		t.Fatalf("versions = %v, want 2", versions)
	}
	wantKeys(t, versions[0], "date", "text")
	wantValues(t, versions[0], map[string]any{"date": "2026-11-01 10:30:00", "text": "First"})
	wantValues(t, versions[1], map[string]any{"date": "2026-12-02 01:30:00", "text": ""})
}

func TestAboutMeHistoryCutNote(t *testing.T) {
	tools, database := newTools(t)
	const stored = 20
	for index := range stored {
		moment := time.Date(2026, 1, 1+index, 8, 0, 0, 0, time.UTC)
		if _, err := database.AddAboutMe(t.Context(), strings.Repeat("about me ", 200), moment); err != nil {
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

	definitions, err := tools.Definitions(t.Context())
	if err != nil {
		t.Fatalf("Definitions: %v", err)
	}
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

		memories, err := harness.database.Memories(t.Context())
		if err != nil || len(memories) != 1 {
			t.Fatalf("Memories = %v, %v; want one", memories, err)
		}
		var toolRow db.Message
		for _, row := range harness.rows(t, started.ID) {
			if row.Role == "tool" {
				toolRow = row
			}
		}
		if toolRow.ID == 0 || memories[0].MessageID != toolRow.ID || memories[0].Text != "Easy pace 6:00/km" {
			t.Errorf("entry = %+v, tool row = %d; want the entry linked to the tool row", memories[0], toolRow.ID)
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
			step{reply: toolCall("call_1", "remember", `{"kind":"coach_note","key":"easy_target","text":"x"}`)},
			step{reply: answer("sorry")},
		)

		started := harness.start(t, "remember this")

		memories, err := harness.database.Memories(t.Context())
		if err != nil || len(memories) != 0 {
			t.Errorf("Memories = %v, %v; want none", memories, err)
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
		addChatEntry(t, harness.database, db.Memory{Key: "bench_default", Text: "Bench 40 kg"})

		harness.start(t, "forget my bench")

		memories, err := harness.database.Memories(t.Context())
		if err != nil || len(memories) != 0 {
			t.Errorf("Memories = %v, %v; want none left", memories, err)
		}
	})
}

func TestTwoRemembersOnOneKeyInOneRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		twice := llmconnector.Reply{
			ToolCalls: []llmconnector.ToolCall{
				{ID: "call_1", Name: "remember", Arguments: `{"kind":"fact","key":"shoes","text":"Prefers 4 mm drop"}`},
				{ID: "call_2", Name: "remember", Arguments: `{"kind":"fact","key":"shoes","text":"Prefers 8 mm drop"}`},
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
		memories, err := harness.database.Memories(t.Context())
		if err != nil || len(memories) != 1 || memories[0].Text != "Prefers 8 mm drop" {
			t.Errorf("Memories = %v, %v; want only the second text", memories, err)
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

func TestRememberJoinsLineBreaks(t *testing.T) {
	for _, text := range []string{`a\nb`, `a\r\nb`, `  a b\n`} {
		tools, _ := newTools(t)
		arguments := `{"kind":"fact","key":"note","text":"` + text + `"}`

		result := runMemoryTool(t, tools, "remember", arguments)

		if result.Memory == nil || result.Memory.Remember == nil || result.Memory.Remember.Text != "a b" {
			t.Errorf("Memory = %+v, want text %q", result.Memory, "a b")
		}
	}
}

func TestRememberReasonRules(t *testing.T) {
	tools, _ := newTools(t)
	result := runMemoryTool(t, tools, "remember", `{"kind":"coach_note","key":"note","text":"x","reason":"a\nb"}`)
	if result.Memory == nil || result.Memory.Remember == nil || result.Memory.Remember.Reason != "a b" {
		t.Errorf("Memory = %+v, want reason %q", result.Memory, "a b")
	}
	if result.Memory.Reason != "a b" {
		t.Errorf("change reason = %q, want %q", result.Memory.Reason, "a b")
	}

	padded := runMemoryTool(t, tools, "remember", `{"kind":"coach_note","key":"note","text":"x","reason":"  a\n"}`)
	if padded.Memory == nil || padded.Memory.Remember == nil || padded.Memory.Remember.Reason != "a" {
		t.Errorf("Memory = %+v, want reason %q", padded.Memory, "a")
	}

	long := `{"kind":"fact","key":"note","text":"x","reason":"` + strings.Repeat("a", 301) + `"}`
	failed := tools.Run(t.Context(), 0, "remember", long)
	if failed.ErrCode != "bad_arguments" || failed.ErrMessage != "reason is 301 characters, over 300" || failed.Memory != nil {
		t.Errorf("result = %+v, want bad_arguments with the reason message", failed)
	}

	accepted := `{"kind":"fact","key":"note","text":"x","reason":"` + strings.Repeat("ă", 300) + `"}`
	runMemoryTool(t, tools, "remember", accepted)
}

func TestMemoryToolDescriptions(t *testing.T) {
	tools, _ := newTools(t)
	definitions, err := tools.Definitions(t.Context())
	if err != nil {
		t.Fatalf("Definitions: %v", err)
	}
	got := map[string]string{}
	for _, definition := range definitions {
		got[definition.Name] = definition.Description
	}
	want := map[string]string{
		"remember": "Saves an entry to memory; an existing entry with the same key is replaced. " +
			"Returns the saved key and the replaced text, if any.",
		"forget": "Removes a chat entry from memory. Entries from my about-me block can't be removed. " +
			"Returns the removed text.",
	}
	for name, description := range want {
		if got[name] != description {
			t.Errorf("%s description = %q, want %q", name, got[name], description)
		}
	}
}
