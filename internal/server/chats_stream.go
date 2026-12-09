package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
)

// stream relays a chat's events as server-sent events: stored rows after the
// resume point, the current turn state, then live events. It ends when the
// page leaves, the chat's stream closes or the server shuts down.
func (handlers *chatHandlers) stream(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	afterSeq, ok := resumeSeq(writer, request)
	if !ok {
		return
	}
	if _, err := handlers.chat.Chat(request.Context(), chatID); err != nil {
		chatFailure(writer, "open chat stream", err)
		return
	}
	events, unsubscribe := handlers.chat.Subscribe(chatID, afterSeq)
	defer unsubscribe()

	controller := http.NewResponseController(writer)
	// The server's write timeout would cut a stream that is quiet for a while.
	// A writer without deadlines (a test's) has nothing to clear.
	_ = controller.SetWriteDeadline(time.Time{})
	header := writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	_ = controller.Flush() // the page's EventSource opens when the headers arrive

	handlers.relay(writer, controller, request, events)
}

// relay writes events and heartbeats until the stream ends.
func (handlers *chatHandlers) relay(
	writer http.ResponseWriter,
	controller *http.ResponseController,
	request *http.Request,
	events <-chan chat.Event,
) {
	heartbeat := time.NewTicker(heartbeatEvery)
	defer heartbeat.Stop()
	for {
		var frame string
		select {
		case <-request.Context().Done():
			return
		case <-handlers.chat.Closing():
			return
		case <-heartbeat.C:
			frame = ": heartbeat\n\n"
		case event, open := <-events:
			if !open {
				return
			}
			var err error
			if frame, err = handlers.frame(request, event); err != nil {
				slog.Error("build chat stream frame", "err", err)
				return
			}
		}
		if _, err := fmt.Fprint(writer, frame); err != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
	}
}

// frame renders event as one SSE frame. A row's event id is its seq, so the
// browser resends it as Last-Event-ID after a reconnect.
func (handlers *chatHandlers) frame(request *http.Request, event chat.Event) (string, error) {
	if event.Kind == chat.EventTurn {
		return fmt.Sprintf("event: turn\ndata: {\"running\":%t}\n\n", event.Running), nil
	}
	row, err := handlers.toRowJSON(request.Context(), *event.Row)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(row)
	if err != nil {
		return "", fmt.Errorf("encode row %d: %w", row.ID, err)
	}
	return fmt.Sprintf("id: %d\nevent: row\ndata: %s\n\n", row.Seq, data), nil
}

// resumeSeq returns the seq after which to send rows: Last-Event-ID on a
// reconnect, else ?after= on the first open, else 0. It answers 400 itself.
func resumeSeq(writer http.ResponseWriter, request *http.Request) (int, bool) {
	value := request.Header.Get(lastEventIDHeader)
	if value == "" {
		value = request.URL.Query().Get("after")
	}
	if value == "" {
		return 0, true
	}
	seq, err := strconv.Atoi(value)
	if err != nil || seq < 0 {
		writeError(writer, http.StatusBadRequest, "bad resume point")
		return 0, false
	}
	return seq, true
}
