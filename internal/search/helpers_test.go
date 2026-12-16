package search_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
	"github.com/dianabarsan/vibe-training/internal/search"
)

// testZone is the owner's zone in these tests: UTC+2, like Bucharest in winter.
var testZone = time.FixedZone("test", 2*60*60)

// testNow is when the tests' chats happen.
var testNow = time.Date(2026, 12, 9, 7, 44, 0, 0, testZone)

// testEmbedModel is the embedding model of the fake searcher.
const testEmbedModel = "embed-model"

// testCutoff is the search cutoff newTools uses.
const testCutoff = 0.35

// fakeSearcher embeds every query as queryVector, or fails with err.
type fakeSearcher struct {
	err error
}

// queryVector is the fake searcher's vector for every query.
var queryVector = []float32{1, 0}

func (searcher *fakeSearcher) EmbedQuery(context.Context, string) ([]float32, error) {
	if searcher.err != nil {
		return nil, searcher.err
	}
	return queryVector, nil
}

func (searcher *fakeSearcher) Model() string { return testEmbedModel }

// toolResult is one search_past call as the chat runner sees it, before its
// size cut: the JSON body or the error.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
}

// testTools runs search_past.
type testTools struct {
	searchPast llmtools.Tool
}

// newTools opens an empty database and returns search_past over it, with a
// working fake searcher and testCutoff.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	return newToolsWith(t, &fakeSearcher{}, testCutoff)
}

// newToolsWith opens an empty database and returns search_past over it,
// searching with searcher and cutoff.
func newToolsWith(t *testing.T, searcher search.Searcher, cutoff float64) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	tools := search.NewTools(database, searcher, cutoff)
	if len(tools) != 1 || tools[0].Spec.Name != "search_past" {
		t.Fatalf("NewTools = %v, want only search_past", tools)
	}
	return testTools{searchPast: tools[0]}, database
}

// Run calls the tool name, which must be search_past, for chatID.
func (tools testTools) Run(ctx context.Context, chatID int64, name, arguments string) toolResult {
	if name != tools.searchPast.Spec.Name {
		panic("no tool " + name)
	}
	body, err := tools.searchPast.Run(ctx, chatID, arguments)
	if err != nil {
		code := llmtools.CodeReadFailed
		if failure, ok := errors.AsType[*llmtools.Error](err); ok {
			code = failure.Code
		}
		content, _ := json.Marshal(map[string]string{"error": err.Error()})
		return toolResult{Content: string(content), ErrCode: code, ErrMessage: err.Error()}
	}
	content, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return toolResult{Content: string(content)}
}

// runSearch runs search_past, which must succeed, and decodes its result.
func runSearch(t *testing.T, tools testTools, arguments string) map[string]any {
	t.Helper()
	result := tools.Run(t.Context(), 0, "search_past", arguments)
	if result.ErrCode != "" {
		t.Fatalf("search_past(%s): %s: %s", arguments, result.ErrCode, result.ErrMessage)
	}
	return decode(t, result.Content)
}

// runFailing runs a tool that must fail with code and checks the error body.
func runFailing(t *testing.T, tools testTools, name, arguments, code string) {
	t.Helper()
	result := tools.Run(t.Context(), 0, name, arguments)
	if result.ErrCode != code {
		t.Fatalf("%s(%s) code = %q, want %q (content %s)", name, arguments, result.ErrCode, code, result.Content)
	}
	body := decode(t, result.Content)
	if body["error"] != result.ErrMessage || result.ErrMessage == "" {
		t.Errorf("error body = %v, message %q; want the message as error", body, result.ErrMessage)
	}
}

// decode reads a tool result as a JSON object.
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

// openStore opens an empty database in a temporary directory.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return database
}

// userMessage is a user message with content at the given time.
func userMessage(content string, at time.Time) chats.Message {
	return chats.Message{Role: "user", Content: content, CreatedAt: at}
}

// mustCreateChat starts a chat with one user message.
func mustCreateChat(t *testing.T, database *db.DB) (chats.Chat, chats.Message) {
	t.Helper()
	conversation, first, err := chats.CreateChat(t.Context(), database, "hello", userMessage("hello", testNow))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, first
}

// addChatEntry stores a chat entry directly.
func addChatEntry(t *testing.T, database *db.DB, entry memories.Memory) {
	t.Helper()
	entry.Source = memories.SourceChat
	if entry.Kind == "" {
		entry.Kind = memories.KindFact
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
