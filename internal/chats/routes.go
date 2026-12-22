package chats

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// Routes returns the chat routes: the chat list, start, status, one chat,
// send and the live stream.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/chats":                feature.list,
		"POST /api/chats":               feature.start,
		"GET /api/chats/status":         feature.status,
		"GET /api/chats/{id}":           feature.get,
		"POST /api/chats/{id}/messages": feature.send,
		"GET /api/chats/{id}/stream":    feature.stream,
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

func toChatJSON(found Chat) chatJSON {
	return chatJSON(found)
}

func toRowJSON(row Message) rowJSON {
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

func (feature *Feature) list(writer http.ResponseWriter, request *http.Request) {
	conversations, err := feature.service.GetChats(request.Context())
	if err != nil {
		server.InternalError(writer, "list chats", err)
		return
	}
	out := make([]chatJSON, 0, len(conversations))
	for _, found := range conversations {
		out = append(out, toChatJSON(found))
	}
	server.WriteJSON(writer, http.StatusOK, out)
}

func (feature *Feature) status(writer http.ResponseWriter, _ *http.Request) {
	server.WriteJSON(writer, http.StatusOK, map[string]bool{"llm_connected": feature.service.Connected()})
}

func (feature *Feature) start(writer http.ResponseWriter, request *http.Request) {
	text, ok := readText(writer, request)
	if !ok {
		return
	}
	started, err := feature.service.Start(request.Context(), text)
	if err != nil {
		chatFailure(writer, "start chat", err)
		return
	}
	server.WriteJSON(writer, http.StatusCreated, toChatJSON(started))
}

func (feature *Feature) send(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	text, ok := readText(writer, request)
	if !ok {
		return
	}
	if err := feature.service.Send(request.Context(), chatID, text); err != nil {
		chatFailure(writer, "send chat message", err)
		return
	}
	writer.WriteHeader(http.StatusAccepted)
}

func (feature *Feature) get(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	ctx := request.Context()
	found, err := feature.service.GetChat(ctx, chatID)
	if err != nil {
		chatFailure(writer, "read chat", err)
		return
	}
	stored, err := feature.service.GetMessages(ctx, chatID, 0)
	if err != nil {
		server.InternalError(writer, "read chat rows", err)
		return
	}
	rows := make([]rowJSON, 0, len(stored))
	for _, row := range stored {
		rows = append(rows, toRowJSON(row))
	}
	server.WriteJSON(
		writer,
		http.StatusOK,
		chatDetailJSON{
			chatJSON:    toChatJSON(found),
			Rows:        rows,
			TurnRunning: feature.service.Running(chatID),
		},
	)
}

// readText reads a {"text"} body through readBody. The length rules are the
// chat service's.
func readText(writer http.ResponseWriter, request *http.Request) (string, bool) {
	var body textRequest
	if !server.ReadBody(writer, request, &body) {
		return "", false
	}
	return body.Text, true
}

func chatIDOf(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	chatID, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		server.WriteError(writer, http.StatusBadRequest, "bad chat id")
		return 0, false
	}
	return chatID, true
}

// chatFailure answers the errors the chat service has a status for.
func chatFailure(writer http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, ErrNotConnected):
		server.WriteError(writer, http.StatusServiceUnavailable, ErrNotConnected.Error())
	case errors.Is(err, ErrTextEmpty), errors.Is(err, ErrTextTooLong):
		server.WriteError(writer, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrNotFound):
		server.WriteError(writer, http.StatusNotFound, "chat not found")
	default:
		server.InternalError(writer, what, err)
	}
}
