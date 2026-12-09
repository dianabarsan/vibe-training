package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/store"
)

const (
	// maxChatBodyBytes limits the chat POST bodies: the 8,000-character text
	// limit at up to 4 bytes a character fits, escapes included.
	maxChatBodyBytes = 16 << 10
	// heartbeatEvery keeps an idle stream from being closed by proxies.
	heartbeatEvery = 25 * time.Second
	// lastEventIDHeader is what EventSource resends after a reconnect.
	lastEventIDHeader = "Last-Event-ID"
)

// ChatService is the chat the /api/chats routes use. *LiveChats is the real one.
type ChatService interface {
	Connected() bool
	Start(ctx context.Context, text string) (store.Chat, error)
	Send(ctx context.Context, chatID int64, text string) error
	Running(chatID int64) bool
	Subscribe(chatID int64, afterSeq int) (<-chan chat.Event, func())
	// Closing is closed when the server shuts down, to end open streams.
	Closing() <-chan struct{}
	Chats(ctx context.Context) ([]store.Chat, error)
	Chat(ctx context.Context, id int64) (store.Chat, error)
	Messages(ctx context.Context, chatID int64, afterSeq int) ([]store.Message, error)
	// ErrorMessage returns the one-line message of an errors row.
	ErrorMessage(ctx context.Context, id int64) (string, error)
}

// LiveChats joins the chat service and the store behind ChatService.
type LiveChats struct {
	*chat.Service
	db      *store.Store
	closing chan struct{}
	once    sync.Once
}

// NewLiveChats returns the ChatService over service and db.
func NewLiveChats(service *chat.Service, db *store.Store) *LiveChats {
	return &LiveChats{Service: service, db: db, closing: make(chan struct{})}
}

// EndStreams makes every open and later stream end. The HTTP server waits for
// handlers on shutdown, and a stream otherwise lasts until the page leaves.
func (live *LiveChats) EndStreams() {
	live.once.Do(func() { close(live.closing) })
}

// Closing is closed by EndStreams.
func (live *LiveChats) Closing() <-chan struct{} { return live.closing }

// Chats returns every chat, newest first.
func (live *LiveChats) Chats(ctx context.Context) ([]store.Chat, error) {
	return live.db.Chats(ctx)
}

// Chat returns one chat, or store.ErrNotFound.
func (live *LiveChats) Chat(ctx context.Context, id int64) (store.Chat, error) {
	return live.db.Chat(ctx, id)
}

// Messages returns the rows of a chat after afterSeq.
func (live *LiveChats) Messages(ctx context.Context, chatID int64, afterSeq int) ([]store.Message, error) {
	return live.db.Messages(ctx, chatID, afterSeq)
}

// ErrorMessage returns the message of an errors row.
func (live *LiveChats) ErrorMessage(ctx context.Context, id int64) (string, error) {
	return live.db.ErrorMessage(ctx, id)
}

type chatHandlers struct {
	chat ChatService
}

type chatJSON struct {
	ID            int64     `json:"id"`
	Title         string    `json:"title"`
	StartedAt     time.Time `json:"started_at"`
	LastMessageAt time.Time `json:"last_message_at"`
}

type chatDetailJSON struct {
	chatJSON
	Rows        []rowJSON `json:"rows"`
	TurnRunning bool      `json:"turn_running"`
}

// rowJSON is the part of a message the page gets. Content is a pointer so an
// assistant row with only tool calls still sends "", while a tool result is
// never sent.
type rowJSON struct {
	ID           int64     `json:"id"`
	Seq          int       `json:"seq"`
	Turn         int       `json:"turn"`
	Role         string    `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	Content      *string   `json:"content,omitempty"`
	ToolName     string    `json:"tool_name,omitempty"`
	ToolArgs     string    `json:"tool_args,omitempty"`
	IsError      bool      `json:"is_error"`
	ErrorMessage string    `json:"error_message,omitempty"`
	DataFresh    bool      `json:"data_fresh"`
}

type textRequest struct {
	Text string `json:"text"`
}

func toChatJSON(found store.Chat) chatJSON {
	return chatJSON{
		ID:            found.ID,
		Title:         found.Title,
		StartedAt:     found.StartedAt,
		LastMessageAt: found.LastMessageAt,
	}
}

func (handlers *chatHandlers) toRowJSON(ctx context.Context, row store.Message) (rowJSON, error) {
	out := rowJSON{
		ID:        row.ID,
		Seq:       row.Seq,
		Turn:      row.Turn,
		Role:      row.Role,
		CreatedAt: row.CreatedAt,
		IsError:   row.IsError,
		DataFresh: row.DataFresh,
	}
	if row.Role == "tool" {
		out.ToolName, out.ToolArgs = row.ToolName, row.ToolArgs
	} else {
		out.Content = &row.Content
	}
	if row.ErrorID != 0 {
		message, err := handlers.chat.ErrorMessage(ctx, row.ErrorID)
		if err != nil {
			return rowJSON{}, fmt.Errorf("message of error %d: %w", row.ErrorID, err)
		}
		out.ErrorMessage = message
	}
	return out, nil
}

func (handlers *chatHandlers) list(writer http.ResponseWriter, request *http.Request) {
	chats, err := handlers.chat.Chats(request.Context())
	if err != nil {
		internalError(writer, "list chats", err)
		return
	}
	out := make([]chatJSON, 0, len(chats))
	for _, found := range chats {
		out = append(out, toChatJSON(found))
	}
	writeJSON(writer, http.StatusOK, out)
}

func (handlers *chatHandlers) status(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]bool{"llm_connected": handlers.chat.Connected()})
}

func (handlers *chatHandlers) start(writer http.ResponseWriter, request *http.Request) {
	text, ok := readText(writer, request)
	if !ok {
		return
	}
	started, err := handlers.chat.Start(request.Context(), text)
	if err != nil {
		chatFailure(writer, "start chat", err)
		return
	}
	writeJSON(writer, http.StatusCreated, toChatJSON(started))
}

func (handlers *chatHandlers) send(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	text, ok := readText(writer, request)
	if !ok {
		return
	}
	if err := handlers.chat.Send(request.Context(), chatID, text); err != nil {
		chatFailure(writer, "send chat message", err)
		return
	}
	writer.WriteHeader(http.StatusAccepted)
}

func (handlers *chatHandlers) get(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	ctx := request.Context()
	found, err := handlers.chat.Chat(ctx, chatID)
	if err != nil {
		chatFailure(writer, "read chat", err)
		return
	}
	stored, err := handlers.chat.Messages(ctx, chatID, 0)
	if err != nil {
		internalError(writer, "read chat rows", err)
		return
	}
	rows := make([]rowJSON, 0, len(stored))
	for _, row := range stored {
		out, err := handlers.toRowJSON(ctx, row)
		if err != nil {
			internalError(writer, "build chat row", err)
			return
		}
		rows = append(rows, out)
	}
	writeJSON(
		writer,
		http.StatusOK,
		chatDetailJSON{
			chatJSON:    toChatJSON(found),
			Rows:        rows,
			TurnRunning: handlers.chat.Running(chatID),
		},
	)
}

// readText reads and decodes a {"text"} body, answering 400 itself on failure.
// The length rules are the chat service's.
func readText(writer http.ResponseWriter, request *http.Request) (string, bool) {
	request.Body = http.MaxBytesReader(writer, request.Body, maxChatBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	var body textRequest
	if err := decoder.Decode(&body); err != nil {
		writeError(writer, http.StatusBadRequest, "bad request")
		return "", false
	}
	return body.Text, true
}

func chatIDOf(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	chatID, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		writeError(writer, http.StatusBadRequest, "bad chat id")
		return 0, false
	}
	return chatID, true
}

// chatFailure answers the errors the chat service has a status for.
func chatFailure(writer http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, chat.ErrNotConnected):
		writeError(writer, http.StatusServiceUnavailable, chat.ErrNotConnected.Error())
	case errors.Is(err, chat.ErrTextEmpty), errors.Is(err, chat.ErrTextTooLong):
		writeError(writer, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(writer, http.StatusNotFound, "chat not found")
	default:
		internalError(writer, what, err)
	}
}
