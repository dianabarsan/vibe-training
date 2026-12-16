package chats_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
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
