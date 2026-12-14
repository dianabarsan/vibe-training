package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
)

const (
	// heartbeatEvery keeps an idle stream from being closed by proxies.
	heartbeatEvery = 25 * time.Second
	// streamWriteTimeout bounds each frame's write; a client that stops reading
	// is dropped after it.
	streamWriteTimeout = 10 * time.Second
	// lastEventIDHeader is what EventSource resends after a reconnect.
	lastEventIDHeader = "Last-Event-ID"
)

// ChatService is the chat the /api/chats routes use. *LiveChats is the real one.
type ChatService interface {
	Connected() bool
	Start(ctx context.Context, text string) (chat.Chat, error)
	Send(ctx context.Context, chatID int64, text string) error
	Running(chatID int64) bool
	// Subscribe fails when the chat or its backlog can't be read.
	Subscribe(ctx context.Context, chatID int64, afterSeq int) (<-chan chat.Event, func(), error)
	// Closing is closed by EndStreams, to end open streams.
	Closing() <-chan struct{}
	// EndStreams makes every open and later stream end, at shutdown.
	EndStreams()
	Chats(ctx context.Context) ([]chat.Chat, error)
	Chat(ctx context.Context, id int64) (chat.Chat, error)
	Messages(ctx context.Context, chatID int64, afterSeq int) ([]chat.Message, error)
}

// LiveChats joins the chat service and the store behind ChatService.
type LiveChats struct {
	*chat.Service
	database *db.DB
	closing  chan struct{}
	once     sync.Once
}

// NewLiveChats returns the ChatService over service and db.
func NewLiveChats(service *chat.Service, database *db.DB) *LiveChats {
	return &LiveChats{Service: service, database: database, closing: make(chan struct{})}
}

// EndStreams makes every open and later stream end. The HTTP server waits for
// handlers on shutdown, and a stream otherwise lasts until the page leaves.
func (live *LiveChats) EndStreams() {
	live.once.Do(func() { close(live.closing) })
}

// Closing is closed by EndStreams.
func (live *LiveChats) Closing() <-chan struct{} { return live.closing }

// Chats returns every chat, newest first.
func (live *LiveChats) Chats(ctx context.Context) ([]chat.Chat, error) {
	return chat.Chats(ctx, live.database)
}

// Chat returns one chat, or db.ErrNotFound.
func (live *LiveChats) Chat(ctx context.Context, id int64) (chat.Chat, error) {
	return chat.ChatByID(ctx, live.database, id)
}

// Messages returns the rows of a chat after afterSeq.
func (live *LiveChats) Messages(ctx context.Context, chatID int64, afterSeq int) ([]chat.Message, error) {
	return chat.Messages(ctx, live.database, chatID, afterSeq)
}

type chatHandlers struct {
	service ChatService
}

// ChatRoutes is the chat feature: the chat list, start, status, one chat,
// send and the live stream.
func ChatRoutes(chats ChatService) Feature {
	return &chatHandlers{service: chats}
}

// EndStreams ends every open chat stream at shutdown.
func (handlers *chatHandlers) EndStreams() { handlers.service.EndStreams() }

func (handlers *chatHandlers) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/chats":                handlers.list,
		"POST /api/chats":               handlers.start,
		"GET /api/chats/status":         handlers.status,
		"GET /api/chats/{id}":           handlers.get,
		"POST /api/chats/{id}/messages": handlers.send,
		"GET /api/chats/{id}/stream":    handlers.stream,
	}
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

func toChatJSON(found chat.Chat) chatJSON {
	return chatJSON{
		ID:            found.ID,
		Title:         found.Title,
		StartedAt:     found.StartedAt,
		LastMessageAt: found.LastMessageAt,
	}
}

func toRowJSON(row chat.Message) rowJSON {
	out := rowJSON{
		ID:           row.ID,
		Seq:          row.Seq,
		Turn:         row.Turn,
		Role:         row.Role,
		CreatedAt:    row.CreatedAt,
		IsError:      row.IsError,
		ErrorMessage: row.ErrorMessage,
		DataFresh:    row.DataFresh,
	}
	if row.Role == "tool" {
		out.ToolName, out.ToolArgs = row.ToolName, row.ToolArgs
	} else {
		out.Content = &row.Content
	}
	return out
}

func (handlers *chatHandlers) list(writer http.ResponseWriter, request *http.Request) {
	chats, err := handlers.service.Chats(request.Context())
	if err != nil {
		InternalError(writer, "list chats", err)
		return
	}
	out := make([]chatJSON, 0, len(chats))
	for _, found := range chats {
		out = append(out, toChatJSON(found))
	}
	WriteJSON(writer, http.StatusOK, out)
}

func (handlers *chatHandlers) status(writer http.ResponseWriter, _ *http.Request) {
	WriteJSON(writer, http.StatusOK, map[string]bool{"llm_connected": handlers.service.Connected()})
}

func (handlers *chatHandlers) start(writer http.ResponseWriter, request *http.Request) {
	text, ok := readText(writer, request)
	if !ok {
		return
	}
	started, err := handlers.service.Start(request.Context(), text)
	if err != nil {
		chatFailure(writer, "start chat", err)
		return
	}
	WriteJSON(writer, http.StatusCreated, toChatJSON(started))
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
	if err := handlers.service.Send(request.Context(), chatID, text); err != nil {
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
	found, err := handlers.service.Chat(ctx, chatID)
	if err != nil {
		chatFailure(writer, "read chat", err)
		return
	}
	stored, err := handlers.service.Messages(ctx, chatID, 0)
	if err != nil {
		InternalError(writer, "read chat rows", err)
		return
	}
	rows := make([]rowJSON, 0, len(stored))
	for _, row := range stored {
		rows = append(rows, toRowJSON(row))
	}
	WriteJSON(
		writer,
		http.StatusOK,
		chatDetailJSON{
			chatJSON:    toChatJSON(found),
			Rows:        rows,
			TurnRunning: handlers.service.Running(chatID),
		},
	)
}

// readText reads a {"text"} body through readBody. The length rules are the
// chat service's.
func readText(writer http.ResponseWriter, request *http.Request) (string, bool) {
	var body textRequest
	if !ReadBody(writer, request, &body) {
		return "", false
	}
	return body.Text, true
}

func chatIDOf(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	chatID, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(writer, http.StatusBadRequest, "bad chat id")
		return 0, false
	}
	return chatID, true
}

// chatFailure answers the errors the chat service has a status for.
func chatFailure(writer http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, chat.ErrNotConnected):
		WriteError(writer, http.StatusServiceUnavailable, chat.ErrNotConnected.Error())
	case errors.Is(err, chat.ErrTextEmpty), errors.Is(err, chat.ErrTextTooLong):
		WriteError(writer, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrNotFound):
		WriteError(writer, http.StatusNotFound, "chat not found")
	default:
		InternalError(writer, what, err)
	}
}
