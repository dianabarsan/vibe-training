package chat

import (
	"sync"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// Event kinds.
const (
	EventRow  = "row"  // a saved row, in Row
	EventTurn = "turn" // a turn started or ended, in Running
)

// listenerBuffer is how many live events a listener may fall behind before
// it is dropped (N10).
const listenerBuffer = 64

// Event is one item of a chat's live stream.
type Event struct {
	Kind    string
	Row     *store.Message
	Running bool
}

// chatState is the in-memory state of one chat: its turn and its listeners.
// mu also orders saves, so rows are published in seq order.
type chatState struct {
	mu sync.Mutex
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
// full is dropped and its stream closed. state.mu must be held.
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
// state.mu must be held.
func (state *chatState) setRunningLocked(running bool) {
	state.running = running
	state.publishLocked(Event{Kind: EventTurn, Running: running})
}

// listenLocked registers a listener whose stream starts with backlog and
// the current turn state. state.mu must be held.
func (state *chatState) listenLocked(backlog []store.Message) chan Event {
	listener := make(chan Event, len(backlog)+1+listenerBuffer)
	for index := range backlog {
		listener <- Event{Kind: EventRow, Row: &backlog[index]}
	}
	listener <- Event{Kind: EventTurn, Running: state.running}
	state.listeners[listener] = struct{}{}
	return listener
}

// remove drops listener and closes its stream, if it is still registered.
func (state *chatState) remove(listener chan Event) {
	state.mu.Lock()
	defer state.mu.Unlock()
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
	state.mu.Lock()
	defer state.mu.Unlock()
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
