package chats

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const (
	// maxTextLength is the longest message, in characters.
	maxTextLength = 8000
	// titleLength is the longest chat title, in characters: the start of the
	// first message.
	titleLength = 60
)

var (
	// ErrNotConnected means no model is configured: starting or sending
	// answers 503, while old chats still open.
	ErrNotConnected = errors.New("LLM not connected: set LLM_API_KEY")
	// ErrTextEmpty means the message text is empty or only whitespace.
	ErrTextEmpty = errors.New("text is required")
	// ErrTextTooLong means the message text is over maxTextLength characters.
	ErrTextTooLong = fmt.Errorf("text is over %d characters", maxTextLength)
)

// Model is the chat model; *llmconnector.Client satisfies it.
type Model interface {
	Chat(ctx context.Context, messages []llmconnector.Message, tools []llmconnector.Tool) (llmconnector.Reply, error)
}

// SyncState reports the sync worker's status. Chat only reads it: a turn
// never waits for a sync.
type SyncState interface {
	Status(ctx context.Context) garminsync.Status
}

// Waker is told after each saved row, so new pieces get embedded;
// *history.Waker satisfies it.
type Waker interface {
	Wake()
}

// Service runs chat turns in the background, one per chat at a time, and
// streams saved rows to listeners.
type Service struct {
	database *db.DB
	model    Model
	tools    *Toolbox
	sync     SyncState
	waker    Waker
	location *time.Location
	now      func() time.Time

	// ctx is given to every turn; Shutdown cancels it, which cancels the
	// model call in flight.
	ctx    context.Context
	cancel context.CancelFunc
	turns  sync.WaitGroup

	mutex  sync.Mutex
	closed bool
	chats  map[int64]*chatState
}

// NewService returns a service. A nil model means not connected; a nil waker
// is never told.
func NewService(
	database *db.DB,
	model Model,
	tools []llmtools.Tool,
	syncState SyncState,
	waker Waker,
	location *time.Location,
	now func() time.Time,
) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		database: database,
		model:    model,
		tools:    NewToolbox(tools),
		sync:     syncState,
		waker:    waker,
		location: location,
		now:      now,
		ctx:      ctx,
		cancel:   cancel,
		chats:    map[int64]*chatState{},
	}
}

// GetChats returns every chat, newest first.
func (service *Service) GetChats(ctx context.Context) ([]Chat, error) {
	return GetChats(ctx, service.database)
}

// GetChat returns one chat, or db.ErrNotFound.
func (service *Service) GetChat(ctx context.Context, id int64) (Chat, error) {
	return GetChat(ctx, service.database, id)
}

// GetMessages returns the rows of a chat after afterSeq.
func (service *Service) GetMessages(ctx context.Context, chatID int64, afterSeq int) ([]Message, error) {
	return GetMessages(ctx, service.database, chatID, afterSeq)
}

// Connected reports whether a model is configured.
func (service *Service) Connected() bool {
	return service.model != nil
}

// Start creates a chat with text as its first message and starts its turn.
func (service *Service) Start(ctx context.Context, text string) (Chat, error) {
	if err := service.check(text); err != nil {
		return Chat{}, err
	}
	first := service.userMessage(0, 1, text, service.sync.Status(ctx))
	created, _, err := CreateChat(ctx, service.database, title(text), first)
	if err != nil {
		return Chat{}, fmt.Errorf("start chat: %w", err)
	}
	service.wake()
	state := service.addState(created.ID, newChatState(1))
	state.mutex.Lock()
	defer state.mutex.Unlock()
	service.launchLocked(created.ID, state)
	return created, nil
}

// Send adds text to the chat as a new turn's message. During a running turn
// it joins that turn's goroutine: the turn ends after its current round and
// the new one follows. An unknown chat gives db.ErrNotFound.
func (service *Service) Send(ctx context.Context, chatID int64, text string) error {
	if err := service.check(text); err != nil {
		return err
	}
	state, err := service.state(ctx, chatID)
	if err != nil {
		return err
	}
	status := service.sync.Status(ctx)
	state.mutex.Lock()
	defer state.mutex.Unlock()
	message := service.userMessage(chatID, state.turn+1, text, status)
	if _, err := service.saveLocked(
		ctx,
		state,
		message,
		nil,
		nil,
	); err != nil {
		return fmt.Errorf("send to chat %d: %w", chatID, err)
	}
	state.turn = message.Turn
	if state.running {
		state.pending = true
		return nil
	}
	service.launchLocked(chatID, state)
	return nil
}

// Running reports whether chatID has a turn running.
func (service *Service) Running(chatID int64) bool {
	service.mutex.Lock()
	state := service.chats[chatID]
	service.mutex.Unlock()
	if state == nil {
		return false
	}
	state.mutex.Lock()
	defer state.mutex.Unlock()
	return state.running
}

// Subscribe returns chatID's stream: the stored rows after afterSeq (read
// with ctx, the request's), the current turn state, then live events. The stream closes when the listener
// falls behind or on Shutdown. An unknown chat or a failed read of the
// chat or its backlog is an error and no stream. The returned
// function unsubscribes; it may be called more than once.
func (service *Service) Subscribe(ctx context.Context, chatID int64, afterSeq int) (<-chan Event, func(), error) {
	if service.isClosed() {
		return closedStream(), func() {}, nil
	}
	state, err := service.state(ctx, chatID)
	if err != nil {
		service.logUnlessStopped("open chat stream", chatID, err)
		return nil, nil, fmt.Errorf("open chat %d stream: %w", chatID, err)
	}
	state.mutex.Lock()
	defer state.mutex.Unlock()
	if service.isClosed() {
		return closedStream(), func() {}, nil
	}
	backlog, err := GetMessages(ctx, service.database, chatID, afterSeq)
	if err != nil {
		service.logUnlessStopped("read chat stream backlog", chatID, err)
		return nil, nil, fmt.Errorf("read chat %d stream backlog: %w", chatID, err)
	}
	listener := state.listenLocked(backlog)
	return listener, func() { state.remove(listener) }, nil
}

// Shutdown cancels running turns, waits for them to end and closes every
// stream; rows saved so far stay and no errors row is written. Later messages
// are saved but start no turn.
func (service *Service) Shutdown() {
	service.mutex.Lock()
	service.closed = true
	service.mutex.Unlock()
	service.cancel()
	service.turns.Wait()
	service.mutex.Lock()
	states := make([]*chatState, 0, len(service.chats))
	for _, state := range service.chats {
		states = append(states, state)
	}
	service.mutex.Unlock()
	for _, state := range states {
		state.closeAll()
	}
}

// check refuses a message when there is no model or its text is unusable.
func (service *Service) check(text string) error {
	switch {
	case service.model == nil:
		return ErrNotConnected
	case strings.TrimSpace(text) == "":
		return ErrTextEmpty
	case utf8.RuneCountInString(text) > maxTextLength:
		return ErrTextTooLong
	}
	return nil
}

// userMessage builds a user row seen with the sync state status.
func (service *Service) userMessage(chatID int64, turn int, text string, status garminsync.Status) Message {
	message := Message{ChatID: chatID, Turn: turn, Role: roleUser, Content: text}
	applyStatus(&message, status)
	message.CreatedAt = service.now()
	return message
}

// applyStatus sets message's sync fields from status: the same value as the
// prompt's data line for that model call.
func applyStatus(message *Message, status garminsync.Status) {
	message.SyncID = status.LastSyncID
	message.DataFresh = status.LastSyncDone
}

// state returns chatID's state, loading its latest turn on first use.
func (service *Service) state(ctx context.Context, chatID int64) (*chatState, error) {
	service.mutex.Lock()
	state := service.chats[chatID]
	service.mutex.Unlock()
	if state != nil {
		return state, nil
	}
	if _, err := GetChat(ctx, service.database, chatID); err != nil {
		return nil, err
	}
	rows, err := GetMessages(ctx, service.database, chatID, 0)
	if err != nil {
		return nil, err
	}
	latest := 0
	for _, row := range rows {
		latest = max(latest, row.Turn)
	}
	return service.addState(chatID, newChatState(latest)), nil
}

// addState stores state for chatID unless one is already there, and returns
// the stored one.
func (service *Service) addState(chatID int64, state *chatState) *chatState {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if existing := service.chats[chatID]; existing != nil {
		return existing
	}
	service.chats[chatID] = state
	return state
}

func (service *Service) isClosed() bool {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.closed
}

// launchLocked starts a turn goroutine for chatID unless the service is shut
// down. state.mutex must be held.
func (service *Service) launchLocked(chatID int64, state *chatState) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if service.closed {
		return
	}
	state.setRunningLocked(true)
	service.turns.Go(func() { service.runTurns(chatID, state) })
}

// saveLocked saves message and publishes the saved row. failure, when not nil,
// is linked to it; change, when not nil, is applied in the same transaction.
// state.mutex must be held.
func (service *Service) saveLocked(
	ctx context.Context,
	state *chatState,
	message Message,
	failure *errorlog.Error,
	change *memories.Change,
) (Message, error) {
	var saved Message
	var err error
	switch {
	case failure != nil:
		saved, err = AddErrorMessage(ctx, service.database, message, *failure)
	case change != nil:
		saved, err = AddMessageWithMemory(ctx, service.database, message, *change)
	default:
		saved, err = AddMessage(ctx, service.database, message)
	}
	if err != nil {
		return Message{}, err
	}
	service.wake()
	state.publishLocked(Event{Type: EventRow, Row: &saved})
	return saved, nil
}

// wake tells the waker, if any, that a row was saved.
func (service *Service) wake() {
	if service.waker != nil {
		service.waker.Wake()
	}
}

// save is saveLocked taking state.mutex itself.
func (service *Service) save(
	ctx context.Context,
	state *chatState,
	message Message,
	failure *errorlog.Error,
	change *memories.Change,
) (Message, error) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	return service.saveLocked(ctx, state, message, failure, change)
}

// logUnlessStopped logs err, unless Shutdown caused it.
func (service *Service) logUnlessStopped(message string, chatID int64, err error) {
	if service.ctx.Err() == nil {
		slog.Error(message, "chat_id", chatID, "error", err)
	}
}

// title is the chat's title: text on one line, cut at a word to at most
// titleLength characters, or at titleLength inside a longer word.
func title(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= titleLength {
		return string(runes)
	}
	cut := string(runes[:titleLength+1])
	if space := strings.LastIndex(cut, " "); space > 0 {
		return cut[:space]
	}
	return string(runes[:titleLength])
}
