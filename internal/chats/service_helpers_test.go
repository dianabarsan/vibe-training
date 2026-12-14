package chats_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// turnTimeout bounds every wait for an event in these tests. The tests run in
// synctest bubbles, so it is fake time: it passes only when every goroutine
// is blocked and no event can come.
const turnTimeout = 5 * time.Second

// testNow is the fixed start of the test clock: a Wednesday morning.
var testNow = time.Date(2026, 12, 9, 7, 44, 0, 0, testZone)

// step is one scripted model answer. before runs inside the call, before it
// returns; it gets the call's context.
type step struct {
	reply  llmconnector.Reply
	err    error
	before func(ctx context.Context)
}

// fakeModel answers from its script and records every call. Past the
// script's end it answers "ok".
type fakeModel struct {
	mu       sync.Mutex
	script   []step
	messages [][]llmconnector.Message
	tools    [][]llmconnector.Tool
}

func (model *fakeModel) Chat(ctx context.Context, messages []llmconnector.Message, tools []llmconnector.Tool) (llmconnector.Reply, error) {
	model.mu.Lock()
	model.messages = append(model.messages, messages)
	model.tools = append(model.tools, tools)
	next := step{reply: llmconnector.Reply{Content: "ok"}}
	if len(model.script) > 0 {
		next, model.script = model.script[0], model.script[1:]
	}
	model.mu.Unlock()
	if next.before != nil {
		next.before(ctx)
	}
	return next.reply, next.err
}

// calls returns the messages of every call so far.
func (model *fakeModel) calls() [][]llmconnector.Message {
	model.mu.Lock()
	defer model.mu.Unlock()
	return append([][]llmconnector.Message(nil), model.messages...)
}

// toolsOf returns the tools sent with call index.
func (model *fakeModel) toolsOf(index int) []llmconnector.Tool {
	model.mu.Lock()
	defer model.mu.Unlock()
	return model.tools[index]
}

// fakeSync reports a settable status. A hook set with once runs on the next
// Status call only.
type fakeSync struct {
	mu     sync.Mutex
	status garminsync.Status
	hook   func()
}

func (fake *fakeSync) Status(context.Context) garminsync.Status {
	fake.mu.Lock()
	status, hook := fake.status, fake.hook
	fake.hook = nil
	fake.mu.Unlock()
	if hook != nil {
		hook()
	}
	return status
}

func (fake *fakeSync) set(status garminsync.Status) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.status = status
}

func (fake *fakeSync) once(hook func()) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.hook = hook
}

// fakeWaker records, at each Wake, how many pieces were pending then.
type fakeWaker struct {
	t        *testing.T
	database *db.DB
	mu       sync.Mutex
	pending  []int
}

func (waker *fakeWaker) Wake() {
	pieces, err := history.Pending(waker.t.Context(), waker.database, testEmbedModel, 100)
	if err != nil {
		waker.t.Errorf("Pending: %v", err)
	}
	waker.mu.Lock()
	defer waker.mu.Unlock()
	waker.pending = append(waker.pending, len(pieces))
}

// wakes returns the pending count seen at each Wake so far.
func (waker *fakeWaker) wakes() []int {
	waker.mu.Lock()
	defer waker.mu.Unlock()
	return slices.Clone(waker.pending)
}

// harness is a service over a fresh store with a fake model, sync and waker.
type harness struct {
	database *db.DB
	model    *fakeModel
	sync     *fakeSync
	waker    *fakeWaker
	service  *chats.Service
}

// newHarness builds a service whose model answers with script. The clock
// moves 250 ms on every reading.
func newHarness(t *testing.T, script ...step) *harness {
	t.Helper()
	_, database := newTools(t)
	built := &harness{
		database: database,
		model:    &fakeModel{script: script},
		sync:     &fakeSync{},
		waker:    &fakeWaker{t: t, database: database},
	}
	built.service = chats.NewService(
		database,
		built.model,
		toolList(database, &fakeSearcher{}, testCutoff),
		built.sync,
		built.waker,
		testZone,
		steppingClock(),
	)
	t.Cleanup(built.service.Shutdown)
	return built
}

// steppingClock returns a clock that starts at testNow and moves 250 ms per call.
func steppingClock() func() time.Time {
	var mu sync.Mutex
	moment := testNow
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		current := moment
		moment = moment.Add(250 * time.Millisecond)
		return current
	}
}

// start starts a chat and waits for its turns to end.
func (harness *harness) start(t *testing.T, text string) chats.Chat {
	t.Helper()
	started, err := harness.service.Start(t.Context(), text)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	harness.waitIdle(t, started.ID)
	return started
}

// send sends text to chatID and waits for its turns to end.
func (harness *harness) send(t *testing.T, chatID int64, text string) {
	t.Helper()
	if err := harness.service.Send(t.Context(), chatID, text); err != nil {
		t.Fatalf("Send: %v", err)
	}
	harness.waitIdle(t, chatID)
}

// waitIdle waits until every goroutine of the bubble is blocked or done,
// and checks chatID has no running turn then.
func (harness *harness) waitIdle(t *testing.T, chatID int64) {
	t.Helper()
	synctest.Wait()
	if harness.service.Running(chatID) {
		t.Fatalf("chat %d: turn still running", chatID)
	}
}

// nextEvent returns the next event, failing when none comes in time or the
// stream closed.
func nextEvent(t *testing.T, events <-chan chats.Event) chats.Event {
	t.Helper()
	select {
	case event, open := <-events:
		if !open {
			t.Fatal("event stream closed")
		}
		return event
	case <-time.After(turnTimeout):
		t.Fatal("no event in time")
	}
	return chats.Event{}
}

// rows returns every stored row of chatID.
func (harness *harness) rows(t *testing.T, chatID int64) []chats.Message {
	t.Helper()
	rows, err := chats.Messages(t.Context(), harness.database, chatID, 0)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	return rows
}

// onlyChat returns the id of the store's single chat.
func (harness *harness) onlyChat(ctx context.Context, t *testing.T) int64 {
	t.Helper()
	conversations, err := chats.Chats(ctx, harness.database)
	if err != nil || len(conversations) != 1 {
		t.Errorf("Chats = %v, %v; want one chat", conversations, err)
		return 0
	}
	return conversations[0].ID
}

// errorsOf returns the stored errors of errorType.
func (harness *harness) errorsOf(t *testing.T, errorType string) []errorlog.Error {
	t.Helper()
	recorded, err := errorlog.Recent(t.Context(), harness.database.SQL(), errorType, 100)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	return recorded
}

// toolCall is a reply asking for one tool.
func toolCall(id, name, arguments string) llmconnector.Reply {
	return llmconnector.Reply{ToolCalls: []llmconnector.ToolCall{{ID: id, Name: name, Arguments: arguments}}, Model: "test-model"}
}

// answer is a final reply.
func answer(content string) llmconnector.Reply {
	return llmconnector.Reply{Content: content, Model: "test-model"}
}

// sleepRange is valid arguments for get_sleep.
const sleepRange = `{"from":"2026-12-01","to":"2026-12-08"}`

// roles lists the role of each message, "user" etc.
func roles(messages []llmconnector.Message) []string {
	list := make([]string, 0, len(messages))
	for _, message := range messages {
		list = append(list, message.Role)
	}
	return list
}

// rowRoles lists the role and turn of each row as "user/1".
func rowRoles(rows []chats.Message) []string {
	list := make([]string, 0, len(rows))
	for _, row := range rows {
		list = append(list, fmt.Sprintf("%s/%d", row.Role, row.Turn))
	}
	return list
}
