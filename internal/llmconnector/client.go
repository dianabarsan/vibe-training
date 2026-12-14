// Package llmconnector is a small client for OpenAI-compatible
// chat-completions and embeddings APIs, with tool calling.
package llmconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// callTimeout bounds one model call; the caller's context can cancel sooner.
	callTimeout = 120 * time.Second
	// maxResponseBytes caps how much of a chat response is read.
	maxResponseBytes = 4 << 20
	// maxEmbeddingsResponseBytes caps an embeddings response: a batch of 100
	// vectors of a large model (3072-4096 dimensions) is well over 4 MiB.
	maxEmbeddingsResponseBytes = 32 << 20
	chatPath                   = "/chat/completions"
)

// emptyParameters is the schema for a tool that takes no arguments.
var emptyParameters = json.RawMessage(`{
  "type": "object",
  "properties": {}
}`)

// Message is one chat message. Arguments of tool calls are raw JSON text.
type Message struct {
	Role       string
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// ToolCall is a model request to run a tool. Arguments is raw JSON text.
type ToolCall struct {
	ID, Name, Arguments string
}

// Tool describes a function the model may call. Parameters is a JSON Schema.
type Tool struct {
	Name, Description string
	Parameters        json.RawMessage
}

// Reply is the model's answer: text, tool calls, or both.
type Reply struct {
	Content   string
	ToolCalls []ToolCall
	Model     string
	TokensIn  int
	TokensOut int
}

// ProviderError is a non-2xx answer from the provider, or a 2xx whose body
// carries an error. Body is the raw response, kept for the stored error detail.
type ProviderError struct {
	Status        int
	Code, Message string
	Body          string
}

func (err *ProviderError) Error() string {
	text := fmt.Sprintf("model provider returned status %d", err.Status)
	if err.Message != "" {
		text += ": " + err.Message
	}
	return text
}

// Client calls one provider with one model. The API key is only ever sent in
// the Authorization header.
type Client struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
	// now is the clock; tests replace it.
	now func() time.Time
}

// New returns a client for baseURL (without a trailing /chat/completions).
func New(baseURL, apiKey, model string, httpClient *http.Client) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey, model: model, httpClient: httpClient, now: time.Now}
}

// Model is everything the app asks of the model provider. Client is the real
// one; tests pass fakes.
type Model interface {
	Chat(ctx context.Context, messages []Message, tools []Tool) (Reply, error)
	ForceTool(ctx context.Context, messages []Message, tool Tool) (Reply, error)
	Embed(ctx context.Context, model string, texts []string) (Embeddings, error)
}

var _ Model = (*Client)(nil)

// Chat sends the conversation and returns the model's reply. It does not
// retry. A timeout or cancellation wraps the context error.
func (client *Client) Chat(ctx context.Context, messages []Message, tools []Tool) (Reply, error) {
	return client.send(ctx, client.buildRequest(messages, tools))
}

// ForceTool is Chat with one tool the model must call (tool_choice), for
// callers that need structured output. It does not retry.
func (client *Client) ForceTool(ctx context.Context, messages []Message, tool Tool) (Reply, error) {
	request := client.buildRequest(messages, []Tool{tool})
	request.ToolChoice = &wireToolChoice{Type: "function", Function: wireToolChoiceFunction{Name: tool.Name}}
	return client.send(ctx, request)
}

func (client *Client) send(ctx context.Context, request wireRequest) (Reply, error) {
	body, err := client.call(ctx, chatPath, request, maxResponseBytes)
	if err != nil {
		return Reply{}, err
	}
	return parseReply(body)
}

// call posts request as JSON to path under the provider's base URL, with the
// call timeout, and returns the body of a successful answer, read up to limit
// bytes. A non-2xx status or an error object inside a 200 is a *ProviderError.
func (client *Client) call(ctx context.Context, path string, request any, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	body, status, err := client.post(ctx, path, payload, limit)
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, newProviderError(status, body)
	}
	if providerErr, ok := embeddedError(status, body); ok {
		return nil, providerErr
	}
	return body, nil
}

// embeddedError detects providers that answer 200 with an error object.
func embeddedError(status int, body []byte) (*ProviderError, bool) {
	var probe struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &probe) != nil || len(probe.Error) == 0 || string(probe.Error) == "null" {
		return nil, false
	}
	return newProviderError(status, body), true
}

// post sends payload and reads at most limit bytes of the answer.
func (client *Client) post(ctx context.Context, path string, payload []byte, limit int) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+client.apiKey)
	response, err := client.httpClient.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("call model provider: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read model response: %w", err)
	}
	if len(body) > limit {
		return nil, 0, fmt.Errorf("model response too large (over %d bytes)", limit)
	}
	return body, response.StatusCode, nil
}

type wireRequest struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
	Tools    []wireTool    `json:"tools,omitempty"`
	// ToolChoice is only set by ForceTool.
	ToolChoice *wireToolChoice `json:"tool_choice,omitempty"`
}

type wireToolChoice struct {
	Type     string                 `json:"type"`
	Function wireToolChoiceFunction `json:"function"`
}

type wireToolChoiceFunction struct {
	Name string `json:"name"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type wireToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function wireFunctionCall `json:"function"`
}

type wireFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (client *Client) buildRequest(messages []Message, tools []Tool) wireRequest {
	request := wireRequest{Model: client.model, Messages: make([]wireMessage, 0, len(messages))}
	for _, message := range messages {
		request.Messages = append(request.Messages, toWireMessage(message))
	}
	for _, tool := range tools {
		if len(tool.Parameters) == 0 || string(tool.Parameters) == "null" {
			tool.Parameters = emptyParameters
		}
		request.Tools = append(request.Tools, wireTool{Type: "function", Function: wireFunction(tool)})
	}
	return request
}

// toWireMessage sends null content for an assistant message that only calls
// tools, which providers expect.
func toWireMessage(message Message) wireMessage {
	wire := wireMessage{Role: message.Role, ToolCallID: message.ToolCallID}
	if message.Content != "" || len(message.ToolCalls) == 0 {
		wire.Content = &message.Content
	}
	for _, call := range message.ToolCalls {
		wire.ToolCalls = append(
			wire.ToolCalls,
			wireToolCall{
				ID:       call.ID,
				Type:     "function",
				Function: wireFunctionCall{Name: call.Name, Arguments: call.Arguments},
			},
		)
	}
	return wire
}

type wireResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   *string        `json:"content"`
			ToolCalls []wireToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func parseReply(body []byte) (Reply, error) {
	var response wireResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return Reply{}, fmt.Errorf("decode model response: %w", err)
	}
	if len(response.Choices) == 0 {
		return Reply{}, errors.New("model response has no choices")
	}
	message := response.Choices[0].Message
	reply := Reply{
		Model:     response.Model,
		TokensIn:  response.Usage.PromptTokens,
		TokensOut: response.Usage.CompletionTokens,
	}
	if message.Content != nil {
		reply.Content = *message.Content
	}
	for _, call := range message.ToolCalls {
		reply.ToolCalls = append(reply.ToolCalls, ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: call.Function.Arguments})
	}
	return reply, nil
}

// newProviderError reads the {"error": {"code", "message"}} shape when the
// body has it, or {"error": "text"}; OpenRouter's code may be a number or a
// string.
func newProviderError(status int, body []byte) *ProviderError {
	providerErr := &ProviderError{Status: status, Body: string(body), Message: defaultErrorMessage(status)}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return providerErr
	}
	var text string
	if json.Unmarshal(envelope.Error, &text) == nil && text != "" {
		providerErr.Message = text
		return providerErr
	}
	var detail struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(envelope.Error, &detail) != nil {
		return providerErr
	}
	if detail.Message != "" {
		providerErr.Message = detail.Message
	}
	if json.Unmarshal(detail.Code, &text) == nil {
		providerErr.Code = text
	} else if detail.Code != nil && string(detail.Code) != "null" {
		providerErr.Code = string(detail.Code)
	}
	return providerErr
}

// defaultErrorMessage is used when the body gives no message; a 2xx status
// text such as "OK" would be misleading.
func defaultErrorMessage(status int) string {
	if status >= 200 && status <= 299 {
		return "model provider returned an error"
	}
	return http.StatusText(status)
}
