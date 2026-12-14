package server

import (
	"encoding/json"
	"fmt"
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
	if _, err := handlers.service.Chat(request.Context(), chatID); err != nil {
		chatFailure(writer, "open chat stream", err)
		return
	}
	// A failure here is a database failure: answer 500, not 200 and a close,
	// so the page's EventSource stops instead of reconnecting (decision 25).
	events, unsubscribe, err := handlers.service.Subscribe(request.Context(), chatID, afterSeq)
	if err != nil {
		InternalError(writer, "open chat stream", err)
		return
	}
	defer unsubscribe()

	controller := http.NewResponseController(writer)
	header := writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	// The page's EventSource opens when the headers arrive.
	if !writeFrame(writer, controller, "") {
		return
	}
	handlers.relay(writer, controller, request, events)
}

// writeFrame writes frame and flushes, with a fresh write deadline for this
// frame alone (the server's write timeout would cut a quiet stream; none at
// all would let a client that stops reading hold Shutdown). A writer without
// deadlines (a test's) ignores the deadline. It reports whether the stream
// is still writable.
func writeFrame(writer http.ResponseWriter, controller *http.ResponseController, frame string) bool {
	_ = controller.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	if _, err := fmt.Fprint(writer, frame); err != nil {
		return false
	}
	return controller.Flush() == nil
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
		case <-handlers.service.Closing():
			return
		case <-heartbeat.C:
			frame = ": heartbeat\n\n"
		case event, open := <-events:
			if !open {
				return
			}
			frame = eventFrame(event)
		}
		if !writeFrame(writer, controller, frame) {
			return
		}
	}
}

// eventFrame renders event as one SSE frame. A row's event id is its seq, so
// the browser resends it as Last-Event-ID after a reconnect.
func eventFrame(event chat.Event) string {
	if event.Kind == chat.EventTurn {
		return fmt.Sprintf("event: turn\ndata: {\"running\":%t}\n\n", event.Running)
	}
	row := toRowJSON(*event.Row)
	data, _ := json.Marshal(row) // rowJSON holds only strings, numbers, bools and times: it always encodes
	return fmt.Sprintf("id: %d\nevent: row\ndata: %s\n\n", row.Seq, data)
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
		WriteError(writer, http.StatusBadRequest, "bad resume point")
		return 0, false
	}
	return seq, true
}
