package server_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/store"
)

var chatStart = time.Date(2026, 12, 9, 7, 44, 0, 0, time.UTC)

func sampleChats() []store.Chat {
	return []store.Chat{
		{ID: 2, Title: "Newer", StartedAt: chatStart.Add(time.Hour), LastMessageAt: chatStart.Add(2 * time.Hour)},
		{ID: 1, Title: "Older", StartedAt: chatStart, LastMessageAt: chatStart.Add(time.Minute)},
	}
}

func TestChatRoutesNeedLogin(t *testing.T) {
	handler, _ := chatHandler(t, &fakeChat{})
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/chats"},
		{"POST", "/api/chats"},
		{"GET", "/api/chats/1"},
		{"POST", "/api/chats/1/messages"},
		{"GET", "/api/chats/1/stream"},
		{"GET", "/api/chats/status"},
	} {
		rec := do(handler, dataRequestWithBody(route.method, route.path, nil, `{"text":"hi"}`))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without login = %d, want 401", route.method, route.path, rec.Code)
		}
	}
}

func TestChatsList(t *testing.T) {
	fake := &fakeChat{chats: sampleChats()}
	handler, cookie := chatHandler(t, fake)

	rec := do(handler, dataRequest("GET", "/api/chats", cookie))
	var got []map[string]any
	decode(t, rec, &got)
	if rec.Code != http.StatusOK || len(got) != 2 {
		t.Fatalf("GET /api/chats = %d %s, want 200 with 2 chats", rec.Code, rec.Body)
	}
	want := map[string]any{
		"id":              float64(2),
		"title":           "Newer",
		"started_at":      "2026-12-09T08:44:00Z",
		"last_message_at": "2026-12-09T09:44:00Z",
	}
	for key, value := range want {
		if got[0][key] != value {
			t.Errorf("chat[0][%q] = %v, want %v", key, got[0][key], value)
		}
	}
	if len(got[0]) != len(want) {
		t.Errorf("chat has fields %v, want only %d", got[0], len(want))
	}
}

func TestChatsListEmptyIsArray(t *testing.T) {
	handler, cookie := chatHandler(t, &fakeChat{})
	if body := do(handler, dataRequest("GET", "/api/chats", cookie)).Body.String(); strings.TrimSpace(body) != "[]" {
		t.Errorf("empty list = %q, want []", body)
	}
}

func TestChatsListFailure(t *testing.T) {
	handler, cookie := chatHandler(t, &fakeChat{chatsErr: errors.New("disk")})
	if rec := do(handler, dataRequest("GET", "/api/chats", cookie)); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET /api/chats = %d, want 500", rec.Code)
	}
}

func TestChatStatus(t *testing.T) {
	for _, connected := range []bool{true, false} {
		handler, cookie := chatHandler(t, &fakeChat{connected: connected})
		var got map[string]bool
		rec := do(handler, dataRequest("GET", "/api/chats/status", cookie))
		decode(t, rec, &got)
		if rec.Code != http.StatusOK || got["llm_connected"] != connected {
			t.Errorf("status = %d %v, want llm_connected %v", rec.Code, got, connected)
		}
	}
}

func TestStartChat(t *testing.T) {
	fake := &fakeChat{connected: true, chats: sampleChats()[1:]}
	handler, cookie := chatHandler(t, fake)

	rec := post(handler, cookie, "/api/chats", `{"text":"how was my week?"}`)
	var got map[string]any
	decode(t, rec, &got)
	if rec.Code != http.StatusCreated || got["id"] != float64(1) || got["title"] != "Older" {
		t.Errorf("POST /api/chats = %d %s, want 201 with chat 1", rec.Code, rec.Body)
	}
	if fake.gotText != "how was my week?" {
		t.Errorf("Start got text %q", fake.gotText)
	}
}

func TestStartChatChecks(t *testing.T) {
	for _, test := range []struct {
		name     string
		body     string
		startErr error
		want     int
		message  string
	}{
		{"empty", `{"text":""}`, chat.ErrTextEmpty, http.StatusBadRequest, "text is required"},
		{"too long", `{"text":"x"}`, chat.ErrTextTooLong, http.StatusBadRequest, "over"},
		{"bad json", `{"text":`, nil, http.StatusBadRequest, "bad request"},
		{"unknown field", `{"x":1}`, nil, http.StatusBadRequest, "bad request"},
		{"body over 16 KB", `{"text":"` + strings.Repeat("a", 16<<10) + `"}`, nil, http.StatusRequestEntityTooLarge, "too large"},
		{"not connected", `{"text":"hi"}`, chat.ErrNotConnected, http.StatusServiceUnavailable, "LLM not connected: set LLM_API_KEY"},
		{"store failure", `{"text":"hi"}`, errors.New("disk"), http.StatusInternalServerError, "internal error"},
	} {
		fake := &fakeChat{startErr: test.startErr}
		handler, cookie := chatHandler(t, fake)
		rec := post(handler, cookie, "/api/chats", test.body)
		var got map[string]string
		decode(t, rec, &got)
		if rec.Code != test.want || !strings.Contains(got["error"], test.message) {
			t.Errorf("%s: %d %s, want %d containing %q", test.name, rec.Code, rec.Body, test.want, test.message)
		}
	}
}

func TestSendMessage(t *testing.T) {
	fake := &fakeChat{}
	handler, cookie := chatHandler(t, fake)

	rec := post(handler, cookie, "/api/chats/7/messages", `{"text":"and sleep?"}`)
	if rec.Code != http.StatusAccepted || fake.gotChatID != 7 || fake.gotText != "and sleep?" {
		t.Errorf("send = %d, chat %d text %q, want 202 for chat 7", rec.Code, fake.gotChatID, fake.gotText)
	}
}

func TestSendMessageChecks(t *testing.T) {
	for _, test := range []struct {
		name    string
		path    string
		body    string
		sendErr error
		want    int
	}{
		{"unknown chat", "/api/chats/9/messages", `{"text":"hi"}`, store.ErrNotFound, http.StatusNotFound},
		{"empty", "/api/chats/1/messages", `{"text":" "}`, chat.ErrTextEmpty, http.StatusBadRequest},
		{"too long", "/api/chats/1/messages", `{"text":"x"}`, chat.ErrTextTooLong, http.StatusBadRequest},
		{"bad json", "/api/chats/1/messages", `nope`, nil, http.StatusBadRequest},
		{"body over 16 KB", "/api/chats/1/messages", `{"text":"` + strings.Repeat("a", 16<<10) + `"}`, nil, http.StatusRequestEntityTooLarge},
		{"bad id", "/api/chats/abc/messages", `{"text":"hi"}`, nil, http.StatusBadRequest},
		{"not connected", "/api/chats/1/messages", `{"text":"hi"}`, chat.ErrNotConnected, http.StatusServiceUnavailable},
		{"store failure", "/api/chats/1/messages", `{"text":"hi"}`, errors.New("disk"), http.StatusInternalServerError},
	} {
		handler, cookie := chatHandler(t, &fakeChat{sendErr: test.sendErr})
		if rec := post(handler, cookie, test.path, test.body); rec.Code != test.want {
			t.Errorf("%s: %d %s, want %d", test.name, rec.Code, rec.Body, test.want)
		}
	}
}

func chatRows() []store.Message {
	return []store.Message{
		{ID: 10, Seq: 1, Turn: 1, Role: "user", Content: "hi", CreatedAt: chatStart, DataFresh: true, SyncID: 4},
		{
			ID: 11, Seq: 2, Turn: 1, Round: 1, Role: "assistant", Content: "", ToolCalls: `[{"id":"c1"}]`,
			Model: "m", TokensIn: 5, CreatedAt: chatStart.Add(time.Second),
		},
		{
			ID: 12, Seq: 3, Turn: 1, Round: 1, Role: "tool", Content: `{"nights":[]}`, ToolCallID: "c1",
			ToolName: "get_sleep", ToolArgs: `{"from":"2026-12-01"}`, IsError: true, ErrorID: 99, ErrorMessage: "bad range",
			CreatedAt: chatStart.Add(2 * time.Second),
		},
	}
}

func TestGetChatRows(t *testing.T) {
	handler, cookie := chatHandler(t, &fakeChat{chats: sampleChats(), rows: chatRows(), running: true})

	rec := do(handler, dataRequest("GET", "/api/chats/1", cookie))
	var got struct {
		ID          int64            `json:"id"`
		Title       string           `json:"title"`
		Rows        []map[string]any `json:"rows"`
		TurnRunning bool             `json:"turn_running"`
	}
	decode(t, rec, &got)
	if rec.Code != http.StatusOK || got.ID != 1 || got.Title != "Older" || !got.TurnRunning || len(got.Rows) != 3 {
		t.Fatalf("GET chat = %d %s", rec.Code, rec.Body)
	}
	checkRows(t, got.Rows)
}

// checkRows checks the page's view of chatRows: content on user and assistant
// rows only, tool name, args and error message on the tool row, no internals.
func checkRows(t *testing.T, rows []map[string]any) {
	t.Helper()
	user, assistant, tool := rows[0], rows[1], rows[2]
	if user["content"] != "hi" || user["data_fresh"] != true || user["role"] != "user" || user["seq"] != float64(1) {
		t.Errorf("user row = %v", user)
	}
	if content, found := assistant["content"]; !found || content != "" {
		t.Errorf("assistant row content = %v, found %v, want empty string", content, found)
	}
	if _, found := tool["content"]; found {
		t.Errorf("tool row has content: %v", tool)
	}
	if tool["tool_name"] != "get_sleep" || tool["tool_args"] != `{"from":"2026-12-01"}` || tool["is_error"] != true ||
		tool["error_message"] != "bad range" {
		t.Errorf("tool row = %v", tool)
	}
	for _, row := range rows {
		for _, hidden := range []string{"round", "tool_calls", "tool_call_id", "model", "tokens_in", "sync_id", "chat_id"} {
			if _, found := row[hidden]; found {
				t.Errorf("row %v has %q", row["seq"], hidden)
			}
		}
	}
}

func TestGetChatNoRowsIsArray(t *testing.T) {
	handler, cookie := chatHandler(t, &fakeChat{chats: sampleChats()})
	if body := do(handler, dataRequest("GET", "/api/chats/1", cookie)).Body.String(); !strings.Contains(body, `"rows":[]`) {
		t.Errorf("body = %s, want empty rows array", body)
	}
}

func TestGetChatErrors(t *testing.T) {
	disk := errors.New("disk")
	for _, test := range []struct {
		name string
		path string
		fake *fakeChat
		want int
	}{
		{"unknown", "/api/chats/9", &fakeChat{chats: sampleChats()}, http.StatusNotFound},
		{"bad id", "/api/chats/x", &fakeChat{}, http.StatusBadRequest},
		{"chat read", "/api/chats/1", &fakeChat{chatErr: disk}, http.StatusInternalServerError},
		{"rows read", "/api/chats/1", &fakeChat{chats: sampleChats(), rowsErr: disk}, http.StatusInternalServerError},
	} {
		handler, cookie := chatHandler(t, test.fake)
		if rec := do(handler, dataRequest("GET", test.path, cookie)); rec.Code != test.want {
			t.Errorf("%s: %d %s, want %d", test.name, rec.Code, rec.Body, test.want)
		}
	}
}

func TestChatResponsesNeverLeakKeys(t *testing.T) {
	const secret = "sk-secret-llm-key"
	leaky := errors.New("provider said " + secret)
	handler, cookie := chatHandler(t, &fakeChat{
		chats:    sampleChats(),
		rows:     chatRows(),
		startErr: leaky,
		sendErr:  leaky,
	})
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/chats"},
		{"POST", "/api/chats"},
		{"GET", "/api/chats/1"},
		{"POST", "/api/chats/1/messages"},
		{"GET", "/api/chats/status"},
	} {
		rec := do(handler, dataRequestWithBody(route.method, route.path, cookie, `{"text":"hi"}`))
		if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Header().Get("Set-Cookie"), secret) {
			t.Errorf("%s %s leaks the key: %s", route.method, route.path, rec.Body)
		}
	}
}
