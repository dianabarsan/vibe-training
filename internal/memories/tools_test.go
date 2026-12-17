package memories_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const (
	coachArguments = `{"type":"coach_note","key":"easy_target","text":"Easy pace 6:00/km","reason":"HR falling"}`
	factArguments  = `{"type":"fact","key":"bench_default","text":"Bench press default 40 kg","date":"2026-11-02 18:20:11"}`
)

// testNow is the tools' clock.
var testNow = time.Date(2026, 12, 9, 7, 44, 0, 0, testZone)

// toolResult is one tool call as the chat runner sees it, before its size
// cut: the JSON body or the error, and the memory change to save.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
	Memory     *memories.Change
}

// testTools runs the memory feature's tools by name.
type testTools map[string]llmtools.Tool

// newTools opens an empty database and returns the memory tools over it, at
// testNow in testZone.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone}, Now: func() time.Time { return testNow }}
	tools := testTools{}
	for _, tool := range memories.BuildTools(env, nil, nil) {
		tools[tool.Spec.Name] = tool
	}
	return tools, database
}

// Definitions returns the tools as the model sees them.
func (tools testTools) Definitions() []llmconnector.Tool {
	var definitions []llmconnector.Tool
	for _, tool := range tools {
		definitions = append(definitions, tool.Spec)
	}
	return definitions
}

// Run calls the tool name with arguments.
func (tools testTools) Run(t *testing.T, name, arguments string) toolResult {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Fatalf("no tool %q", name)
	}
	body, err := tool.Run(t.Context(), 0, arguments)
	if err != nil {
		code := "read_failed"
		if failure, ok := errors.AsType[*llmtools.Error](err); ok {
			code = failure.Code
		}
		content, _ := json.Marshal(map[string]string{"error": err.Error()})
		return toolResult{Content: string(content), ErrCode: code, ErrMessage: err.Error()}
	}
	var change *memories.Change
	if result, ok := body.(memories.ToolResult); ok {
		body, change = result.Body, &result.Change
	}
	if list, ok := body.(llmtools.List); ok {
		object := map[string]any{list.Key: list.Items}
		maps.Copy(object, list.Fields)
		body = object
	}
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("%s body does not encode: %v", name, err)
	}
	return toolResult{Content: string(content), Memory: change}
}

// runMemoryTool runs a tool that must succeed and returns the whole result.
func runMemoryTool(t *testing.T, tools testTools, name, arguments string) toolResult {
	t.Helper()
	result := tools.Run(t, name, arguments)
	if result.ErrCode != "" {
		t.Fatalf("%s(%s): %s: %s", name, arguments, result.ErrCode, result.ErrMessage)
	}
	return result
}

// runTool runs a tool that must succeed and decodes its result.
func runTool(t *testing.T, tools testTools, name, arguments string) map[string]any {
	t.Helper()
	return decode(t, runMemoryTool(t, tools, name, arguments).Content)
}

// rememberRejected runs remember, which must fail with bad_arguments, its
// message as the error.
func rememberRejected(t *testing.T, tools testTools, arguments string) {
	t.Helper()
	result := tools.Run(t, "remember", arguments)
	if result.ErrCode != "bad_arguments" {
		t.Fatalf("remember(%s) code = %q, want bad_arguments (content %s)", arguments, result.ErrCode, result.Content)
	}
	body := decode(t, result.Content)
	if body["error"] != result.ErrMessage || result.ErrMessage == "" {
		t.Errorf("error body = %v, message %q; want the message as error", body, result.ErrMessage)
	}
}

func decode(t *testing.T, content string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, content)
	}
	return body
}

// items returns the list under key in a decoded result.
func items(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := body[key].([]any)
	if !ok {
		t.Fatalf("result has no list %q: %v", key, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// addChatEntry stores a chat entry through a remember row, as chat does.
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

func TestRememberSavesEntry(t *testing.T) {
	tools, _ := newTools(t)

	result := runMemoryTool(t, tools, "remember", coachArguments)

	wantValues(t, decode(t, result.Content), map[string]any{"saved": "easy_target"})
	if _, found := decode(t, result.Content)["replaced"]; found {
		t.Errorf("a new key has replaced: %s", result.Content)
	}
	want := memories.Memory{
		Key:    "easy_target",
		Type:   memories.TypeCoachNote,
		Source: memories.SourceChat,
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
		memories.Memory{Key: "easy_target", Type: memories.TypeCoachNote, Text: "Easy pace 6:10/km", Reason: "old"},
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
		`{"type":"fact","key":"injury","text":"Sore ankle","date":"2026-03-01","approx":true}`,
	)

	if got := result.Memory.Remember; got.Date != "2026-03-01 00:00:00" || !got.Approx {
		t.Errorf("entry = %+v, want 2026-03-01 00:00:00 approx", got)
	}
}

func TestRememberDefaultDateIsNow(t *testing.T) {
	tools, _ := newTools(t)

	result := runMemoryTool(t, tools, "remember", `{"type":"fact","key":"bench_default","text":"Bench 40 kg"}`)

	if got := result.Memory.Remember; got.Date != testNow.In(testZone).Format(time.DateTime) || got.Approx {
		t.Errorf("entry = %+v, want %s, not approx", got, testNow.In(testZone).Format(time.DateTime))
	}
}

func TestRememberCoachNoteNeedsReason(t *testing.T) {
	tools, _ := newTools(t)

	rememberRejected(t, tools, `{"type":"coach_note","key":"easy_target","text":"Easy pace 6:00/km"}`)

	result := tools.Run(t, "remember", `{"type":"coach_note","key":"easy_target","text":"x"}`)
	if result.ErrMessage != "a coach_note needs a reason" || result.Memory != nil {
		t.Errorf("result = %+v, want the reason message and no change", result)
	}
}

func TestRememberBadType(t *testing.T) {
	tools, _ := newTools(t)

	rememberRejected(t, tools, `{"type":"opinion","key":"easy_target","text":"x"}`)
	rememberRejected(t, tools, `{"key":"easy_target","text":"x"}`)
}

func TestRememberBadEntry(t *testing.T) {
	tools, _ := newTools(t)

	result := tools.Run(t, "remember", `{"type":"fact","key":"Bad Key","text":"x"}`)

	if result.ErrCode != "bad_arguments" || result.ErrMessage != `key "Bad Key" must be lowercase letters, digits and _, starting with a letter` {
		t.Errorf("result = %+v, want bad_arguments with the CheckEntry message", result)
	}
	if result.Memory != nil {
		t.Errorf("Memory = %+v, want none", result.Memory)
	}
	rememberRejected(t, tools, `{"type":"fact","key":"ok","text":"x","approx":true}`)
	rememberRejected(t, tools, `{"type":"fact","key":"ok","text":"x","extra":1}`)
}

func TestForgetRemoves(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(t, database, memories.Memory{Key: "bench_default", Text: "Bench 40 kg"})

	result := runMemoryTool(t, tools, "forget", `{"key":"bench_default","reason":"I changed gyms"}`)

	wantValues(t, decode(t, result.Content), map[string]any{"removed": "Bench 40 kg"})
	want := memories.Change{Forget: "bench_default", Reason: "I changed gyms"}
	if result.Memory == nil || *result.Memory != want {
		t.Errorf("Memory = %+v, want %+v", result.Memory, want)
	}
}

func TestForgetBlockKey(t *testing.T) {
	tools, database := newTools(t)
	if _, err := memories.AddAboutMe(t.Context(), database, "Goal: half", testNow); err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	newest, err := memories.GetNewestAboutMe(t.Context(), database)
	if err != nil {
		t.Fatalf("GetNewestAboutMe: %v", err)
	}
	entries := []memories.Memory{{Key: "goal", Type: memories.TypeFact, Text: "Half marathon"}}
	if _, err := memories.WriteSplit(
		t.Context(), database,
		newest.ID,
		entries,
	); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}

	result := tools.Run(t, "forget", `{"key":"goal","reason":"done"}`)

	if result.ErrCode != "not_found" || result.ErrMessage != "goal is from your about-me block; only you can change it" {
		t.Errorf("result = %+v, want the block message", result)
	}
}

func TestForgetUnknownKey(t *testing.T) {
	tools, _ := newTools(t)

	result := tools.Run(t, "forget", `{"key":"nothing","reason":"x"}`)

	if result.ErrCode != "not_found" || result.ErrMessage != "no memory entry nothing" || result.Memory != nil {
		t.Errorf("result = %+v, want not_found 'no memory entry nothing'", result)
	}
}

func TestForgetNeedsReason(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(t, database, memories.Memory{Key: "bench_default", Text: "Bench 40 kg"})

	result := tools.Run(t, "forget", `{"key":"bench_default","reason":" "}`)

	if result.ErrCode != "bad_arguments" || result.ErrMessage != "reason is required" {
		t.Errorf("result = %+v, want bad_arguments 'reason is required'", result)
	}
}

func TestAboutMeHistoryOldestFirst(t *testing.T) {
	tools, database := newTools(t)
	if _, err := memories.AddAboutMe(t.Context(), database, "First", time.Date(2026, 11, 1, 8, 30, 0, 0, time.UTC)); err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	if _, err := memories.AddAboutMe(t.Context(), database, "", time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC)); err != nil {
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

func TestRememberJoinsLineBreaks(t *testing.T) {
	for _, text := range []string{`a\nb`, `a\r\nb`, `  a b\n`} {
		tools, _ := newTools(t)
		arguments := `{"type":"fact","key":"note","text":"` + text + `"}`

		result := runMemoryTool(t, tools, "remember", arguments)

		if result.Memory == nil || result.Memory.Remember == nil || result.Memory.Remember.Text != "a b" {
			t.Errorf("Memory = %+v, want text %q", result.Memory, "a b")
		}
	}
}

func TestRememberReasonRules(t *testing.T) {
	tools, _ := newTools(t)
	result := runMemoryTool(t, tools, "remember", `{"type":"coach_note","key":"note","text":"x","reason":"a\nb"}`)
	if result.Memory == nil || result.Memory.Remember == nil || result.Memory.Remember.Reason != "a b" {
		t.Errorf("Memory = %+v, want reason %q", result.Memory, "a b")
	}
	if result.Memory.Reason != "a b" {
		t.Errorf("change reason = %q, want %q", result.Memory.Reason, "a b")
	}

	padded := runMemoryTool(t, tools, "remember", `{"type":"coach_note","key":"note","text":"x","reason":"  a\n"}`)
	if padded.Memory == nil || padded.Memory.Remember == nil || padded.Memory.Remember.Reason != "a" {
		t.Errorf("Memory = %+v, want reason %q", padded.Memory, "a")
	}

	long := `{"type":"fact","key":"note","text":"x","reason":"` + strings.Repeat("a", 301) + `"}`
	failed := tools.Run(t, "remember", long)
	if failed.ErrCode != "bad_arguments" || failed.ErrMessage != "reason is 301 characters, over 300" || failed.Memory != nil {
		t.Errorf("result = %+v, want bad_arguments with the reason message", failed)
	}

	accepted := `{"type":"fact","key":"note","text":"x","reason":"` + strings.Repeat("ă", 300) + `"}`
	runMemoryTool(t, tools, "remember", accepted)
}

// wantValues checks item holds each value in want, compared as JSON.
func wantValues(t *testing.T, item map[string]any, want map[string]any) {
	t.Helper()
	for key, value := range want {
		got, _ := json.Marshal(item[key])
		expected, _ := json.Marshal(value)
		if string(got) != string(expected) {
			t.Errorf("%s = %s, want %s", key, got, expected)
		}
	}
}

// wantKeys checks that item has exactly the keys in want.
func wantKeys(t *testing.T, item map[string]any, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(item))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("keys = %v\nwant %v", got, want)
	}
}

func TestToolRememberDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["remember"].Spec,
		"Saves an entry to memory; an existing entry with the same key is replaced. "+
			"Returns the saved key and the replaced text, if any.",
		`{
  "type": "object",
  "properties": {
    "type": {
      "type": "string",
      "enum": [
        "fact",
        "coach_note"
      ],
      "description": "fact (about me) or coach_note (your judgment)"
    },
    "key": {
      "type": "string",
      "description": "topic key: lowercase letters, digits and _, starting with a letter, max 40 characters"
    },
    "text": {
      "type": "string",
      "description": "the entry, max 300 characters"
    },
    "reason": {
      "type": "string",
      "description": "why; required for coach_note"
    },
    "date": {
      "type": "string",
      "description": "when it became true, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD; default now"
    },
    "approx": {
      "type": "boolean",
      "description": "true when you worked the date out; only with date"
    }
  },
  "required": [
    "type",
    "key",
    "text"
  ]
}`)
}

func TestToolForgetDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["forget"].Spec,
		"Removes a chat entry from memory. "+
			"Entries from my about-me block can't be removed. "+
			"Returns the removed text.",
		`{
  "type": "object",
  "properties": {
    "key": {
      "type": "string",
      "description": "key of the entry to remove"
    },
    "reason": {
      "type": "string",
      "description": "why the entry is no longer true"
    }
  },
  "required": [
    "key",
    "reason"
  ]
}`)
}

func TestToolGetAboutMeHistoryDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_about_me_history"].Spec,
		"Returns every version of my about-me block, oldest first, each with the local date it was saved (YYYY-MM-DD HH:MM:SS). "+
			"The last one is current.",
		`{
  "type": "object",
  "properties": {}
}`)
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) {
	t.Helper()
	if spec.Description != description {
		t.Errorf("%s description = %q\nwant %q", spec.Name, spec.Description, description)
	}
	var got, want bytes.Buffer
	if err := json.Compact(&got, spec.Parameters); err != nil {
		t.Fatalf("%s parameters are not JSON: %v", spec.Name, err)
	}
	if err := json.Compact(&want, []byte(parameters)); err != nil {
		t.Fatalf("want parameters are not JSON: %v", err)
	}
	if got.String() != want.String() {
		t.Errorf("%s parameters = %s\nwant %s", spec.Name, got.String(), want.String())
	}
}

func TestToolsReportAClosedDatabase(t *testing.T) {
	tools, database := newTools(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for name, arguments := range map[string]string{
		"remember":             factArguments,
		"forget":               `{"key":"bench_default","reason":"x"}`,
		"get_about_me_history": `{}`,
	} {
		if result := tools.Run(t, name, arguments); result.ErrCode != "read_failed" {
			t.Errorf("%s: code = %q, want read_failed", name, result.ErrCode)
		}
	}
}

func TestRememberRejectsKindArgument(t *testing.T) {
	tools, _ := newTools(t)
	result := tools.Run(t, "remember", `{"kind":"fact","key":"note","text":"x"}`)
	if result.ErrCode != "bad_arguments" || !strings.Contains(result.ErrMessage, `"kind"`) {
		t.Errorf("remember with kind = %q %q, want bad_arguments naming kind", result.ErrCode, result.ErrMessage)
	}
}
