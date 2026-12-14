package chats_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// scoreVector is a unit vector whose cosine with queryVector is score.
func scoreVector(score float64) []float32 {
	return []float32{
		float32(score),
		float32(math.Sqrt(1 - score*score)),
	}
}

// embedPending gives each piece pending for model whose text is in scores a
// vector scoring that much against queryVector. Other pieces stay pending.
func embedPending(t *testing.T, database *db.DB, model string, scores map[string]float64) {
	t.Helper()
	pieces, err := history.Pending(t.Context(), database, model, 100)
	if err != nil {
		t.Fatalf("PendingDocuments: %v", err)
	}
	var embedded []history.Embedded
	for _, piece := range pieces {
		score, ok := scores[piece.Text]
		if !ok {
			continue
		}
		embedded = append(embedded, history.Embedded{
			ID:     piece.ID,
			Vector: history.Encode(scoreVector(score)),
			Model:  model,
			At:     testNow,
		})
	}
	if err := history.SaveEmbeddings(t.Context(), database, embedded); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}
}

// startChat starts a chat with one user message at moment.
func startChat(t *testing.T, database *db.DB, text string, moment time.Time) int64 {
	t.Helper()
	started, _, err := chats.CreateChat(
		t.Context(), database,
		text,
		chats.Message{Role: "user", Content: text, Turn: 1, CreatedAt: moment},
	)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return started.ID
}

// addRow adds message to its chat.
func addRow(t *testing.T, database *db.DB, message chats.Message) {
	t.Helper()
	if _, err := chats.AddMessage(t.Context(), database, message); err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
}

// hitTexts returns each hit's text and score.
func hitTexts(t *testing.T, body map[string]any) []string {
	t.Helper()
	var texts []string
	for _, hit := range items(t, body, "hits") {
		texts = append(texts, hit["text"].(string)+" "+jsonText(t, hit["score"]))
	}
	return texts
}

func jsonText(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %v: %v", value, err)
	}
	return string(encoded)
}

// pretty indents content the way JSON literals are written in these tests.
func pretty(t *testing.T, content string) string {
	t.Helper()
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(content), "", "  "); err != nil {
		t.Fatalf("indent %s: %v", content, err)
	}
	return indented.String()
}

func TestSearchPastBestFive(t *testing.T) {
	tools, database := newTools(t)
	scores := map[string]float64{
		"ninety":       0.9,
		"eighty":       0.8,
		"eighty-five":  0.847,
		"seventy":      0.7,
		"sixty older":  0.6,
		"sixty newer":  0.6,
		"fifty":        0.5,
		"below cutoff": 0.2,
	}
	day := testNow.AddDate(0, 0, -20)
	for _, text := range slices.Sorted(maps.Keys(scores)) {
		moment := day
		if text == "sixty newer" {
			moment = day.Add(time.Hour)
		}
		startChat(t, database, text, moment)
	}
	embedPending(t, database, testEmbedModel, scores)

	body := runSearch(t, tools, `{"query": "ankle"}`)

	want := []string{"ninety 0.9", "eighty-five 0.85", "eighty 0.8", "seventy 0.7", "sixty newer 0.6"}
	if got := hitTexts(t, body); !slices.Equal(got, want) {
		t.Errorf("hits = %v\nwant %v", got, want)
	}
	if _, ok := body["note"]; ok {
		t.Errorf("note = %v, want none", body["note"])
	}
}

func TestSearchPastCutoff(t *testing.T) {
	tools, database := newToolsWith(t, &fakeSearcher{}, 0.6)
	startChat(t, database, "close but not enough", testNow)
	startChat(t, database, "far", testNow)
	embedPending(t, database, testEmbedModel, map[string]float64{"close but not enough": 0.59, "far": 0.1})

	result := tools.Run(t.Context(), 0, "search_past", `{"query": "ankle"}`)

	if result.ErrCode != "" || result.Content != `{"hits":[],"note":"no matches"}` {
		t.Errorf("result = %+v, want no matches", result)
	}
}

func TestSearchPastFilters(t *testing.T) {
	tools, database := newTools(t)
	early := time.Date(2026, 11, 2, 18, 20, 11, 0, testZone)
	late := time.Date(2026, 12, 5, 9, 0, 0, 0, testZone)
	chatID := startChat(t, database, "early question", early)
	addRow(t, database, chats.Message{ChatID: chatID, Role: "assistant", Content: "early reply", Turn: 1, Round: 1, CreatedAt: early})
	startChat(t, database, "late question", late)
	embedPending(t, database, testEmbedModel, map[string]float64{"early question": 0.9, "early reply": 0.8, "late question": 0.7})

	tests := []struct {
		name, arguments string
		want            []string
	}{
		{"kind", `{"query": "x", "kind": "model_reply"}`, []string{"early reply 0.8"}},
		{"range", `{"query": "x", "from": "2026-12-01", "to": "2026-12-05"}`, []string{"late question 0.7"}},
		{
			"kind and range",
			`{"query": "x", "kind": "user_message", "from": "2026-11-02", "to": "2026-11-02"}`,
			[]string{"early question 0.9"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := hitTexts(t, runSearch(t, tools, test.arguments)); !slices.Equal(got, test.want) {
				t.Errorf("hits = %v, want %v", got, test.want)
			}
		})
	}
	failures := []struct{ arguments, code string }{
		{`{"query": "x", "kind": "tool"}`, "bad_arguments"},
		{`{"query": " "}`, "bad_arguments"},
		{`{"query": "x", "extra": 1}`, "bad_arguments"},
		{`{"query": "x", "from": "2026-12-01"}`, "bad_arguments"},
		{`{"query": "x", "from": "2026-12-05", "to": "2026-12-01"}`, "bad_range"},
	}
	for _, failure := range failures {
		runFailing(t, tools, "search_past", failure.arguments, failure.code)
	}
}

func TestSearchPastSkipsCurrentChat(t *testing.T) {
	tools, database := newTools(t)
	current := startChat(t, database, "my ankle hurts today", testNow)
	startChat(t, database, "ankle sore last month", testNow.AddDate(0, -1, 0))
	embedPending(t, database, testEmbedModel, map[string]float64{"my ankle hurts today": 0.99, "ankle sore last month": 0.6})

	result := tools.Run(t.Context(), current, "search_past", `{"query": "ankle"}`)

	want := []string{"ankle sore last month 0.6"}
	if got := hitTexts(t, decode(t, result.Content)); !slices.Equal(got, want) {
		t.Errorf("hits = %v, want %v", got, want)
	}
}

func TestSearchPastTurnPassesChatID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var built *harness
		built = newHarness(
			t,
			step{reply: answer("rest it")},
			step{
				reply: toolCall("call_1", "search_past", `{"query": "ankle"}`),
				before: func(context.Context) {
					embedPending(t, built.database, testEmbedModel, map[string]float64{
						"ankle sore last month": 0.6,
						"rest it":               0.5,
						"my ankle hurts again":  0.99,
					})
				},
			},
			step{reply: answer("same as before")},
		)
		built.start(t, "ankle sore last month")
		second := built.start(t, "my ankle hurts again")

		rows := built.rows(t, second.ID)
		want := []string{"ankle sore last month 0.6", "rest it 0.5"}
		if got := hitTexts(t, decode(t, rows[2].Content)); !slices.Equal(got, want) {
			t.Errorf("hits = %v, want %v", got, want)
		}
	})
}

func TestSearchPastCurrentModelOnly(t *testing.T) {
	tools, database := newTools(t)
	startChat(t, database, "embedded with the old model", testNow)
	startChat(t, database, "embedded with the current model", testNow)
	embedPending(t, database, "old-model", map[string]float64{"embedded with the old model": 0.99})
	embedPending(t, database, testEmbedModel, map[string]float64{"embedded with the current model": 0.5})

	body := runSearch(t, tools, `{"query": "x"}`)

	want := []string{"embedded with the current model 0.5"}
	if got := hitTexts(t, body); !slices.Equal(got, want) {
		t.Errorf("hits = %v, want %v", got, want)
	}
}

func TestSearchPastEmbedFailed(t *testing.T) {
	tools, _ := newToolsWith(t, &fakeSearcher{err: errors.New("model provider returned status 503: busy")}, testCutoff)

	runFailing(t, tools, "search_past", `{"query": "ankle"}`, "embed_failed")
	result := tools.Run(t.Context(), 0, "search_past", `{"query": "ankle"}`)
	if !strings.Contains(result.ErrMessage, "model provider returned status 503: busy") {
		t.Errorf("message = %q, want the provider's message", result.ErrMessage)
	}
}

func TestSearchPastEmbedFailedIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: toolCall("call_1", "search_past", `{"query": "ankle"}`)})
		_, database := newTools(t)
		harness.database = database
		harness.service = chats.NewService(
			database,
			harness.model,
			toolList(database, &fakeSearcher{err: errors.New("busy")}, testCutoff),
			harness.sync,
			harness.waker,
			testZone,
			steppingClock(),
		)
		t.Cleanup(harness.service.Shutdown)

		harness.start(t, "ankle?")

		recorded := harness.errorsOf(t, "tool")
		if len(recorded) != 1 || recorded[0].Code != "embed_failed" || recorded[0].ToolName != "search_past" {
			t.Errorf("errors = %+v, want one embed_failed row", recorded)
		}
	})
}

func TestSearchPastTextCut(t *testing.T) {
	tools, database := newTools(t)
	long := strings.Repeat("é", 600)
	startChat(t, database, long, testNow)
	embedPending(t, database, testEmbedModel, map[string]float64{long: 0.9})

	hits := items(t, runSearch(t, tools, `{"query": "x"}`), "hits")

	text := hits[0]["text"].(string)
	if utf8.RuneCountInString(text) != 500 || text != strings.Repeat("é", 500) {
		t.Errorf("text has %d characters, want the first 500", utf8.RuneCountInString(text))
	}
}

func TestSearchPastMemoryArchiveHasNoChatID(t *testing.T) {
	tools, database := newTools(t)
	addChatEntry(t, database, memories.Memory{
		Key:    "easy_target",
		Kind:   memories.KindCoachNote,
		Text:   "Easy pace 6:00/km",
		Reason: "HR falling",
	})
	editOnlyEntry(t, database, memories.MemoryEdit{Text: "Easy pace 6:10/km", Reason: "HR up", ArchiveReason: "HR up"})
	chatID := startChat(t, database, "easy pace?", time.Date(2026, 11, 2, 18, 20, 11, 0, testZone))
	scores := map[string]float64{
		"easy_target (coach note): Easy pace 6:00/km. Reason: HR up": 0.483,
		"easy pace?": 0.61,
	}
	embedPending(t, database, testEmbedModel, scores)
	pieces, err := chats.SearchCandidates(t.Context(), database, testEmbedModel, chats.SearchFilter{Kind: history.KindMemoryArchive})
	if err != nil || len(pieces) != 1 {
		t.Fatalf("memory pieces = %v, %v; want one", pieces, err)
	}
	messageID := lastRowID(t, database, chatID)

	result := tools.Run(t.Context(), 0, "search_past", `{"query": "easy"}`)

	want := `{
  "hits": [
    {
      "kind": "user_message",
      "date": "2026-11-02 18:20:11",
      "approx": false,
      "text": "easy pace?",
      "link_id": ` + jsonText(t, messageID) + `,
      "chat_id": ` + jsonText(t, chatID) + `,
      "score": 0.61
    },
    {
      "kind": "memory_archive",
      "date": "` + pieces[0].Date + `",
      "approx": false,
      "text": "easy_target (coach note): Easy pace 6:00/km. Reason: HR up",
      "link_id": ` + jsonText(t, pieces[0].LinkID) + `,
      "score": 0.48
    }
  ]
}`
	if got := pretty(t, result.Content); got != want {
		t.Errorf("result =\n%s\nwant\n%s", got, want)
	}
}

// editOnlyEntry edits the store's only memory entry, archiving its old version.
func editOnlyEntry(t *testing.T, database *db.DB, edit memories.MemoryEdit) {
	t.Helper()
	entries, err := memories.Memories(t.Context(), database)
	if err != nil || len(entries) != 1 {
		t.Fatalf("Memories = %v, %v; want one", entries, err)
	}
	if err := memories.EditMemory(t.Context(), database, entries[0].ID, edit, testNow); err != nil {
		t.Fatalf("EditMemory: %v", err)
	}
}

// lastRowID returns the id of chatID's last row.
func lastRowID(t *testing.T, database *db.DB, chatID int64) int64 {
	t.Helper()
	rows, err := chats.Messages(t.Context(), database, chatID, 0)
	if err != nil || len(rows) == 0 {
		t.Fatalf("Messages: %v, %v", rows, err)
	}
	return rows[len(rows)-1].ID
}

func TestGetChat(t *testing.T) {
	tools, database := newTools(t)
	start := time.Date(2026, 11, 2, 18, 20, 11, 0, testZone)
	chatID := startChat(t, database, "My left ankle hurts after the long run", start)
	addRow(t, database, chats.Message{
		ChatID:    chatID,
		Role:      "assistant",
		Content:   "Let me look.",
		ToolCalls: `[{"id":"call_1","type":"function","function":{"name":"get_activity","arguments":"{}"}}]`,
		Turn:      1,
		Round:     1,
		CreatedAt: start.Add(2 * time.Second),
	})
	addRow(t, database, chats.Message{
		ChatID:    chatID,
		Role:      "tool",
		Content:   `{"id": 123}`,
		ToolName:  "get_activity",
		ToolArgs:  `{"id": 123, "full": true}`,
		Turn:      1,
		Round:     1,
		CreatedAt: start.Add(4 * time.Second),
	})
	_, err := chats.AddErrorMessage(
		t.Context(), database,
		chats.Message{
			ChatID:    chatID,
			Role:      "tool",
			Content:   `{"error": "bad"}`,
			ToolName:  "get_sleep",
			ToolArgs:  `{}`,
			IsError:   true,
			Turn:      1,
			Round:     1,
			CreatedAt: start.Add(5 * time.Second),
		},
		errorlog.Error{At: start, Type: "tool", ToolName: "get_sleep", Code: "bad_arguments", Message: "bad"},
	)
	if err != nil {
		t.Fatalf("AddErrorMessage: %v", err)
	}
	addRow(t, database, chats.Message{
		ChatID:    chatID,
		Role:      "assistant",
		Content:   "Your long run was 21 km at 5:40/km ...",
		Turn:      1,
		Round:     2,
		CreatedAt: start.Add(8 * time.Second),
	})

	result := tools.Run(t.Context(), chatID, "get_chat", `{"id": `+jsonText(t, chatID)+`}`)

	want := `{
  "chat": {
    "id": ` + jsonText(t, chatID) + `,
    "started_at": "2026-11-02 18:20:11",
    "title": "My left ankle hurts after the long run"
  },
  "messages": [
    {
      "date": "2026-11-02 18:20:11",
      "role": "user",
      "text": "My left ankle hurts after the long run"
    },
    {
      "date": "2026-11-02 18:20:15",
      "role": "action",
      "text": "get_activity 123 (full)"
    },
    {
      "date": "2026-11-02 18:20:19",
      "role": "assistant",
      "text": "Your long run was 21 km at 5:40/km ..."
    }
  ]
}`
	if result.ErrCode != "" || pretty(t, result.Content) != want {
		t.Errorf("result = %s %s\nwant\n%s", result.ErrCode, pretty(t, result.Content), want)
	}
}

func TestGetChatNotFound(t *testing.T) {
	tools, _ := newTools(t)

	runFailing(t, tools, "get_chat", `{"id": 99}`, "not_found")
	runFailing(t, tools, "get_chat", `{}`, "bad_arguments")
}

func TestGetChatCutKeepsNewest(t *testing.T) {
	tools, database := newTools(t)
	chatID := startChat(t, database, "first", testNow)
	for index := range 60 {
		addRow(t, database, chats.Message{
			ChatID:    chatID,
			Role:      "user",
			Content:   strings.Repeat("x", 500) + jsonText(t, index),
			Turn:      index + 2,
			CreatedAt: testNow,
		})
	}

	result := tools.Run(t.Context(), 0, "get_chat", `{"id": `+jsonText(t, chatID)+`}`)

	body := decode(t, result.Content)
	messages := items(t, body, "messages")
	if result.ErrCode != "truncated" || body["note"] != "result cut; older messages left out" {
		t.Fatalf("code %q, note %v; want truncated with the cut note", result.ErrCode, body["note"])
	}
	if last := messages[len(messages)-1]["text"].(string); !strings.HasSuffix(last, "59") {
		t.Errorf("last message = %q, want the newest", last)
	}
	if object(t, body, "chat")["title"] != "first" {
		t.Errorf("chat = %v, want the header kept", body["chat"])
	}
}

func TestSearchToolDefinitions(t *testing.T) {
	tools, _ := newTools(t)
	definitions := tools.Definitions()
	byName := map[string]string{}
	for _, definition := range definitions {
		byName[definition.Name] = definition.Description + "\n" + string(definition.Parameters)
	}
	for name, parts := range map[string][]string{
		"search_past": {
			"Searches my past chat messages, your past final replies and old memory entries by meaning. " +
				"Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, " +
				"text, link_id, chat_id (messages only) and score; 'no matches' when nothing is close.\n",
			`"what to look for, in plain words"`,
			`"only this kind: user_message, model_reply or memory_archive"`,
			`"first day, local YYYY-MM-DD"`,
			`"last day, local YYYY-MM-DD"`,
		},
		"get_chat": {
			"Returns one past chat: my messages, your final replies and action lines for tool calls, " +
				"oldest first. No tool results; read numbers again with the data tools.\n",
			`"chat_id from a search_past hit"`,
		},
	} {
		for _, part := range parts {
			if !strings.Contains(byName[name], part) {
				t.Errorf("%s lacks %q:\n%s", name, part, byName[name])
			}
		}
	}
}
