package llmconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

const testKey = "sk-secret-key-123"

func newServer(t *testing.T, handler http.HandlerFunc) *llmconnector.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return llmconnector.New(server.URL, testKey, "test/model", server.Client())
}

func TestChatSendsModelToolsAndKey(t *testing.T) {
	var gotPath, gotAuth string
	var body map[string]any
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		gotPath, gotAuth = request.URL.Path, request.Header.Get("Authorization")
		if request.Method != http.MethodPost {
			t.Errorf("method = %s", request.Method)
		}
		raw, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(raw, &body)
		io.WriteString(
			writer,
			`{
  "model": "m",
  "choices": [
    {
      "message": {
        "role": "assistant",
        "content": "hi"
      }
    }
  ]
}`,
		)
	})
	tools := []llmconnector.Tool{{Name: "get_sleep", Description: "sleep", Parameters: json.RawMessage(`{"type":"object"}`)}}
	messages := []llmconnector.Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", ToolCalls: []llmconnector.ToolCall{{ID: "c1", Name: "get_sleep", Arguments: `{"day":"x"}`}}},
		{Role: "tool", Content: "result", ToolCallID: "c1"},
	}

	if _, err := client.Chat(t.Context(), messages, tools); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if gotPath != "/chat/completions" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if body["model"] != "test/model" {
		t.Errorf("model = %v", body["model"])
	}
	sent := body["messages"].([]any)
	if len(sent) != 3 {
		t.Fatalf("messages = %v", sent)
	}
	call := sent[1].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	function := call["function"].(map[string]any)
	if call["id"] != "c1" || call["type"] != "function" || function["name"] != "get_sleep" || function["arguments"] != `{"day":"x"}` {
		t.Errorf("tool call = %v", call)
	}
	if sent[2].(map[string]any)["tool_call_id"] != "c1" {
		t.Errorf("tool message = %v", sent[2])
	}
	tool := body["tools"].([]any)[0].(map[string]any)
	if tool["type"] != "function" || tool["function"].(map[string]any)["name"] != "get_sleep" {
		t.Errorf("tool = %v", tool)
	}
}

func TestChatOmitsToolsWhenNone(t *testing.T) {
	var body map[string]any
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		raw, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(raw, &body)
		io.WriteString(
			writer,
			`{
  "choices": [
    {
      "message": {
        "content": "x"
      }
    }
  ]
}`,
		)
	})
	if _, err := client.Chat(t.Context(), []llmconnector.Message{{Role: "user", Content: "q"}}, nil); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, ok := body["tools"]; ok {
		t.Errorf("tools sent without any: %v", body["tools"])
	}
}

func TestChatParsesToolCalls(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(
			writer,
			`{
  "model": "m",
  "choices": [
    {
      "message": {
        "role": "assistant",
        "content": null,
        "tool_calls": [
          {
            "id": "c1",
            "type": "function",
            "function": {
              "name": "get_sleep",
              "arguments": "{\"day\":\"2026-12-01\"}"
            }
          }
        ]
      }
    }
  ]
}`,
		)
	})
	reply, err := client.Chat(t.Context(), []llmconnector.Message{{Role: "user", Content: "q"}}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	want := llmconnector.ToolCall{ID: "c1", Name: "get_sleep", Arguments: `{"day":"2026-12-01"}`}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0] != want || reply.Content != "" {
		t.Errorf("reply = %+v", reply)
	}
}

func TestChatParsesReplyAndUsage(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(
			writer,
			`{
  "model": "provider/model-v2",
  "choices": [
    {
      "message": {
        "content": "hello"
      }
    }
  ],
  "usage": {
    "prompt_tokens": 11,
    "completion_tokens": 7
  }
}`,
		)
	})
	reply, err := client.Chat(t.Context(), []llmconnector.Message{{Role: "user", Content: "q"}}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply.Content != "hello" || reply.Model != "provider/model-v2" || reply.TokensIn != 11 || reply.TokensOut != 7 {
		t.Errorf("reply = %+v", reply)
	}
}

func TestChatNoChoices(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(
			writer,
			`{
  "choices": []
}`,
		)
	})
	if _, err := client.Chat(t.Context(), nil, nil); err == nil {
		t.Fatal("want error for empty choices")
	}
}

func TestChatBadJSON(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, `not json`)
	})
	if _, err := client.Chat(t.Context(), nil, nil); err == nil {
		t.Fatal("want error for bad JSON")
	}
}

func TestChatProviderError(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantCode string
		wantMsg  string
	}{
		{
			"string code",
			`{
  "error": {
    "code": "invalid_request",
    "message": "bad model"
  }
}`,
			"invalid_request",
			"bad model",
		},
		{
			"numeric code",
			`{
  "error": {
    "code": 402,
    "message": "no credits"
  }
}`,
			"402",
			"no credits",
		},
		{"non-JSON body", `upstream exploded`, "", "Bad Request"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
				writer.WriteHeader(http.StatusBadRequest)
				io.WriteString(writer, test.body)
			})
			_, err := client.Chat(t.Context(), nil, nil)
			providerErr, ok := errors.AsType[*llmconnector.ProviderError](err)
			if !ok {
				t.Fatalf("err = %v, want *ProviderError", err)
			}
			if providerErr.Status != 400 || providerErr.Code != test.wantCode || providerErr.Message != test.wantMsg || providerErr.Body != test.body {
				t.Errorf("ProviderError = %+v", providerErr)
			}
		})
	}
}

func TestChatTimeout(t *testing.T) {
	release := make(chan struct{})
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		select {
		case <-release:
		case <-request.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err := client.Chat(ctx, nil, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestChatKeyNeverInError(t *testing.T) {
	failing := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		io.WriteString(
			writer,
			`{
  "error": {
    "code": 401,
    "message": "bad key"
  }
}`,
		)
	})
	_, providerErr := failing.Chat(t.Context(), nil, nil)

	unreachable := llmconnector.New("http://127.0.0.1:1", testKey, "m", http.DefaultClient)
	_, dialErr := unreachable.Chat(t.Context(), nil, nil)

	for _, err := range []error{providerErr, dialErr} {
		if err == nil || strings.Contains(err.Error(), testKey) {
			t.Errorf("error missing or leaks key: %v", err)
		}
	}
}

func TestChatResponseTooLarge(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(status)
			io.WriteString(writer, strings.Repeat("x", 5<<20))
		})
		_, err := client.Chat(t.Context(), nil, nil)
		if err == nil || !strings.Contains(err.Error(), "too large") {
			t.Errorf("status %d: err = %v, want too large", status, err)
		}
	}
}

func TestChatErrorInside200(t *testing.T) {
	body := `{
  "error": {
    "code": 429,
    "message": "rate limited"
  }
}`
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, body)
	})
	_, err := client.Chat(t.Context(), nil, nil)
	providerErr, ok := errors.AsType[*llmconnector.ProviderError](err)
	if !ok {
		t.Fatalf("err = %v, want *ProviderError", err)
	}
	if providerErr.Status != 200 || providerErr.Code != "429" || providerErr.Message != "rate limited" || providerErr.Body != body {
		t.Errorf("ProviderError = %+v", providerErr)
	}
}

func TestChatHTMLErrorBody(t *testing.T) {
	body := "<html>502 Bad Gateway</html>"
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
		io.WriteString(writer, body)
	})
	_, err := client.Chat(t.Context(), nil, nil)
	providerErr, ok := errors.AsType[*llmconnector.ProviderError](err)
	if !ok || providerErr.Status != 502 || providerErr.Body != body || providerErr.Message != "Bad Gateway" {
		t.Errorf("err = %v (%+v)", err, providerErr)
	}
}

func TestChatNilParametersSendEmptySchema(t *testing.T) {
	var body struct {
		Tools []struct {
			Function struct {
				Parameters json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		raw, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(raw, &body)
		io.WriteString(
			writer,
			`{
  "choices": [
    {
      "message": {
        "content": "x"
      }
    }
  ]
}`,
		)
	})
	if _, err := client.Chat(t.Context(), nil, []llmconnector.Tool{{Name: "now"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if got := string(body.Tools[0].Function.Parameters); got != `{"type":"object","properties":{}}` {
		t.Errorf("parameters = %s", got)
	}
}

func TestChatErrorInside200Shapes(t *testing.T) {
	tests := []struct {
		name, body, wantMsg string
	}{
		{"string error", `{"error":"rate limited"}`, "rate limited"},
		{
			"object without message",
			`{
  "error": {
    "code": 1
  }
}`,
			"model provider returned an error",
		},
		{"other shape", `{"error":42}`, "model provider returned an error"},
		{
			"choices and error",
			`{
  "choices": [
    {
      "message": {
        "content": "x"
      }
    }
  ],
  "error": {
    "message": "boom"
  }
}`,
			"boom",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
				io.WriteString(writer, test.body)
			})
			_, err := client.Chat(t.Context(), nil, nil)
			providerErr, ok := errors.AsType[*llmconnector.ProviderError](err)
			if !ok || providerErr.Status != 200 || providerErr.Message != test.wantMsg || providerErr.Body != test.body {
				t.Errorf("err = %v (%+v)", err, providerErr)
			}
		})
	}
}

func TestChatNullParametersSendEmptySchema(t *testing.T) {
	var body string
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		raw, _ := io.ReadAll(request.Body)
		body = string(raw)
		io.WriteString(
			writer,
			`{
  "choices": [
    {
      "message": {
        "content": "x"
      }
    }
  ]
}`,
		)
	})
	tools := []llmconnector.Tool{{Name: "now", Parameters: json.RawMessage(`null`)}}
	if _, err := client.Chat(t.Context(), nil, tools); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !strings.Contains(body, `"parameters":{"type":"object","properties":{}}`) {
		t.Errorf("body = %s", body)
	}
}

func TestForceToolSendsToolChoice(t *testing.T) {
	var body map[string]any
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		io.WriteString(
			writer,
			`{
  "model": "m",
  "choices": [
    {
      "message": {
        "role": "assistant",
        "content": null,
        "tool_calls": [
          {
            "id": "c1",
            "type": "function",
            "function": {
              "name": "save_entries",
              "arguments": "{\"entries\":[]}"
            }
          }
        ]
      }
    }
  ]
}`,
		)
	})
	tool := llmconnector.Tool{Name: "save_entries", Description: "Save", Parameters: json.RawMessage(`{"type": "object"}`)}
	reply, err := client.ForceTool(t.Context(), []llmconnector.Message{{Role: "user", Content: "q"}}, tool)
	if err != nil {
		t.Fatalf("ForceTool: %v", err)
	}
	wantChoice := map[string]any{
		"type":     "function",
		"function": map[string]any{"name": "save_entries"},
	}
	if !reflect.DeepEqual(body["tool_choice"], wantChoice) {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	if tools, _ := body["tools"].([]any); len(tools) != 1 {
		t.Errorf("tools = %v", body["tools"])
	}
	want := llmconnector.ToolCall{ID: "c1", Name: "save_entries", Arguments: `{"entries":[]}`}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0] != want {
		t.Errorf("reply = %+v", reply)
	}
}

func TestForceToolProviderError(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
		io.WriteString(writer, `{"error": "down"}`)
	})
	_, err := client.ForceTool(t.Context(), nil, llmconnector.Tool{Name: "save_entries"})
	var providerErr *llmconnector.ProviderError
	if !errors.As(err, &providerErr) || providerErr.Status != http.StatusBadGateway {
		t.Errorf("error = %v", err)
	}
}

func TestChatOmitsToolChoice(t *testing.T) {
	var body map[string]any
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		io.WriteString(writer, `{"choices": [{"message": {"content": "hi"}}]}`)
	})
	if _, err := client.Chat(t.Context(), []llmconnector.Message{{Role: "user", Content: "q"}}, nil); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, found := body["tool_choice"]; found {
		t.Errorf("Chat sent tool_choice: %v", body["tool_choice"])
	}
}
