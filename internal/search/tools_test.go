package search_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
	"github.com/dianabarsan/vibe-training/internal/search"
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
	pieces, err := history.GetPendingPieces(t.Context(), database, model, 100)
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
		{"type", `{"query": "x", "type": "model_reply"}`, []string{"early reply 0.8"}},
		{"range", `{"query": "x", "from": "2026-12-01", "to": "2026-12-05"}`, []string{"late question 0.7"}},
		{
			"type and range",
			`{"query": "x", "type": "user_message", "from": "2026-11-02", "to": "2026-11-02"}`,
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
		{`{"query": "x", "type": "tool"}`, "bad_arguments"},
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
		Type:   memories.TypeCoachNote,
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
	pieces, err := search.SearchCandidates(t.Context(), database, testEmbedModel, search.SearchFilter{Type: history.TypeMemoryArchive})
	if err != nil || len(pieces) != 1 {
		t.Fatalf("memory pieces = %v, %v; want one", pieces, err)
	}
	messageID := lastRowID(t, database, chatID)

	result := tools.Run(t.Context(), 0, "search_past", `{"query": "easy"}`)

	want := `{
  "hits": [
    {
      "type": "user_message",
      "date": "2026-11-02 18:20:11",
      "approx": false,
      "text": "easy pace?",
      "link_id": ` + jsonText(t, messageID) + `,
      "chat_id": ` + jsonText(t, chatID) + `,
      "score": 0.61
    },
    {
      "type": "memory_archive",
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
	entries, err := memories.GetMemories(t.Context(), database)
	if err != nil || len(entries) != 1 {
		t.Fatalf("GetMemories = %v, %v; want one", entries, err)
	}
	if err := memories.EditMemory(t.Context(), database, entries[0].ID, edit, testNow); err != nil {
		t.Fatalf("EditMemory: %v", err)
	}
}

// lastRowID returns the id of chatID's last row.
func lastRowID(t *testing.T, database *db.DB, chatID int64) int64 {
	t.Helper()
	rows, err := chats.GetMessages(t.Context(), database, chatID, 0)
	if err != nil || len(rows) == 0 {
		t.Fatalf("GetMessages: %v, %v", rows, err)
	}
	return rows[len(rows)-1].ID
}

func TestToolSearchPastDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools.searchPast.Spec,
		"Searches my past chat messages, your past final replies and old memory entries by meaning. "+
			"Leaves out the current chat. "+
			"Returns up to 5 hits, best first, each with date, approx, type, text, link_id, chat_id (messages only) and score; 'no matches' when nothing is close.",
		`{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "what to look for, in plain words"
    },
    "type": {
      "type": "string",
      "enum": [
        "user_message",
        "model_reply",
        "memory_archive"
      ],
      "description": "only this type: user_message, model_reply or memory_archive"
    },
    "from": {
      "type": "string",
      "description": "first day, local YYYY-MM-DD"
    },
    "to": {
      "type": "string",
      "description": "last day, local YYYY-MM-DD"
    }
  },
  "required": [
    "query"
  ],
  "additionalProperties": false
}`)
}

func TestSearchPastRejectsKindArgument(t *testing.T) {
	tools, _ := newTools(t)
	result := tools.Run(t.Context(), 0, "search_past", `{"query": "x", "kind": "user_message"}`)
	if result.ErrCode != "bad_arguments" || !strings.Contains(result.ErrMessage, `"kind"`) {
		t.Errorf("search_past with kind = %q %q, want bad_arguments naming kind", result.ErrCode, result.ErrMessage)
	}
}
