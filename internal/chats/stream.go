package chats

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// Event types.
const (
	EventRow  = "row"  // a saved row, in Row
	EventTurn = "turn" // a turn started or ended, in Running
)

// listenerBuffer is how many live events a listener may fall behind before
// it is dropped; its stream closes and the browser reconnects and catches up
// from its last seq.
const listenerBuffer = 64

// Event is one item of a chat's live stream.
type Event struct {
	Type    string
	Row     *Message
	Running bool
}

// chatState is the in-memory state of one chat: its turn and its listeners.
// mutex also orders saves, so rows are published in seq order.
type chatState struct {
	mutex sync.Mutex
	// turn is the chat's latest turn number.
	turn int
	// running is true while a turn goroutine owns the chat.
	running bool
	// pending is true when a message arrived during the running turn.
	pending   bool
	listeners map[chan Event]struct{}
}

func newChatState(turn int) *chatState {
	return &chatState{turn: turn, listeners: map[chan Event]struct{}{}}
}

// publishLocked sends event to every listener. A listener whose buffer is
// full is dropped and its stream closed. state.mutex must be held.
func (state *chatState) publishLocked(event Event) {
	for listener := range state.listeners {
		select {
		case listener <- event:
		default:
			state.removeLocked(listener)
		}
	}
}

// setRunningLocked records a change of running and tells the listeners.
// state.mutex must be held.
func (state *chatState) setRunningLocked(running bool) {
	state.running = running
	state.publishLocked(Event{Type: EventTurn, Running: running})
}

// listenLocked registers a listener whose stream starts with backlog and
// the current turn state. state.mutex must be held.
func (state *chatState) listenLocked(backlog []Message) chan Event {
	listener := make(chan Event, len(backlog)+1+listenerBuffer)
	for index := range backlog {
		listener <- Event{Type: EventRow, Row: &backlog[index]}
	}
	listener <- Event{Type: EventTurn, Running: state.running}
	state.listeners[listener] = struct{}{}
	return listener
}

// remove drops listener and closes its stream, if it is still registered.
func (state *chatState) remove(listener chan Event) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.removeLocked(listener)
}

func (state *chatState) removeLocked(listener chan Event) {
	if _, ok := state.listeners[listener]; ok {
		delete(state.listeners, listener)
		close(listener)
	}
}

// closeAll closes every listener's stream.
func (state *chatState) closeAll() {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	for listener := range state.listeners {
		state.removeLocked(listener)
	}
}

// closedStream returns a stream that is already closed.
func closedStream() <-chan Event {
	stream := make(chan Event)
	close(stream)
	return stream
}

const (
	// heartbeatEvery keeps an idle stream from being closed by proxies.
	heartbeatEvery = 25 * time.Second
	// streamWriteTimeout bounds each frame's write; a client that stops reading
	// is dropped after it.
	streamWriteTimeout = 10 * time.Second
	// lastEventIDHeader is what EventSource resends after a reconnect.
	lastEventIDHeader = "Last-Event-ID"
)

// stream relays a chat's events as server-sent events: stored rows after the
// resume point, the current turn state, then live events. It ends when the
// page leaves, the chat's stream closes or the server shuts down.
func (feature *Feature) stream(writer http.ResponseWriter, request *http.Request) {
	chatID, ok := chatIDOf(writer, request)
	if !ok {
		return
	}
	afterSeq, ok := resumeSeq(writer, request)
	if !ok {
		return
	}
	if _, err := feature.service.GetChat(request.Context(), chatID); err != nil {
		chatFailure(writer, "open chat stream", err)
		return
	}
	// A failure here is a database failure: answer 500, not 200 and a close,
	// so the page's EventSource stops instead of reconnecting. Database
	// failures are not retried.
	events, unsubscribe, err := feature.service.Subscribe(request.Context(), chatID, afterSeq)
	if err != nil {
		server.InternalError(writer, "open chat stream", err)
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
	feature.relay(writer, controller, request, events)
}

// writeFrame writes frame and flushes, with a fresh write deadline for this
// frame alone (the server's write timeout would cut a quiet stream; none at
// all would let a client that stops reading hold Shutdown). A writer without
// deadlines (a test's) ignores the deadline. It reports whether the stream
// is still writable. The deadline uses the real clock, not the app's: the
// network compares it with real time, so a fixed test clock would end every
// frame at once.
func writeFrame(writer http.ResponseWriter, controller *http.ResponseController, frame string) bool {
	_ = controller.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	if _, err := fmt.Fprint(writer, frame); err != nil {
		return false
	}
	return controller.Flush() == nil
}

// relay writes events and heartbeats until the stream ends.
func (feature *Feature) relay(
	writer http.ResponseWriter,
	controller *http.ResponseController,
	request *http.Request,
	events <-chan Event,
) {
	heartbeat := time.NewTicker(heartbeatEvery)
	defer heartbeat.Stop()
	for {
		var frame string
		select {
		case <-request.Context().Done():
			return
		case <-feature.closing:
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
func eventFrame(event Event) string {
	if event.Type == EventTurn {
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
		server.WriteError(writer, http.StatusBadRequest, "bad resume point")
		return 0, false
	}
	return seq, true
}
