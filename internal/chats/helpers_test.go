package chats_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/search"
)

// testZone is the owner's zone in these tests: UTC+2, like Bucharest in winter.
var testZone = time.FixedZone("test", 2*60*60)

// testEmbedModel is the embedding model of the fake searcher and the waker.
const testEmbedModel = "embed-model"

// testCutoff is the search cutoff newTools uses.
const testCutoff = 0.35

// fakeSearcher embeds every query as queryVector, or fails with err.
type fakeSearcher struct {
	err error
}

// queryVector is the fake searcher's vector for every query.
var queryVector = []float32{1, 0}

func (searcher *fakeSearcher) EmbedQuery(context.Context, string) ([]float32, error) {
	if searcher.err != nil {
		return nil, searcher.err
	}
	return queryVector, nil
}

func (searcher *fakeSearcher) Model() string { return testEmbedModel }

// newTools opens an empty store and returns tools over it, with a working
// fake searcher and testCutoff.
func newTools(t *testing.T) (*chats.Toolbox, *db.DB) {
	t.Helper()
	return newToolsWith(t, &fakeSearcher{}, testCutoff)
}

// toolList is every registered tool over database at the test clock, the
// way main.go builds them, with search_past searching with searcher and
// cutoff.
func toolList(database *db.DB, searcher search.Searcher, cutoff float64) []llmtools.Tool {
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone}, Now: func() time.Time { return testNow }}
	own := map[string]llmtools.Tool{}
	for _, tool := range search.NewTools(database, searcher, cutoff) {
		own[tool.Spec.Name] = tool
	}
	all := llmtools.Build(env, nil, nil)
	for index, tool := range all {
		if replacement, ok := own[tool.Spec.Name]; ok {
			all[index] = replacement
		}
	}
	return all
}

// newToolsWith opens an empty store and returns every tool over it, with
// search_past searching with searcher and cutoff.
func newToolsWith(t *testing.T, searcher search.Searcher, cutoff float64) (*chats.Toolbox, *db.DB) {
	t.Helper()
	database := openStore(t)
	return chats.NewToolbox(toolList(database, searcher, cutoff)), database
}

// addActivity stores an activity with the given ids, type, start and raw JSON.
func addActivity(t *testing.T, database *db.DB, activity activities.Activity, raw string) {
	t.Helper()
	activity.Day = activity.StartLocal.Format(time.DateOnly)
	activity.Raw = json.RawMessage(raw)
	if _, err := activities.Upsert(t.Context(), database, activity); err != nil {
		t.Fatalf("activities.Upsert %d: %v", activity.ID, err)
	}
}

// at is a local time in testZone.
func at(day, clock string) time.Time {
	moment, err := time.ParseInLocation(time.DateTime, day+" "+clock, testZone)
	if err != nil {
		panic(err)
	}
	return moment
}

// runFailing runs a tool that must fail with code and checks the error body.
func runFailing(t *testing.T, tools *chats.Toolbox, name, arguments, code string) {
	t.Helper()
	result := tools.Run(t.Context(), 0, name, arguments)
	if result.ErrCode != code {
		t.Fatalf("%s(%s) code = %q, want %q (content %s)", name, arguments, result.ErrCode, code, result.Content)
	}
	body := decode(t, result.Content)
	if body["error"] != result.ErrMessage || result.ErrMessage == "" {
		t.Errorf("error body = %v, message %q; want the message as error", body, result.ErrMessage)
	}
}

func decode(t *testing.T, content string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, content)
	}
	return body
}

// items returns the list under key in a decoded result.
func items(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := body[key].([]any)
	if !ok {
		t.Fatalf("result has no list %q: %v", key, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// object returns the object under key in a decoded result.
func object(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	found, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("result has no object %q: %v", key, body)
	}
	return found
}

// wantValues checks the listed values in item, compared as JSON.
func wantValues(t *testing.T, item map[string]any, want map[string]any) {
	t.Helper()
	for key, value := range want {
		got, _ := json.Marshal(item[key])
		expected, _ := json.Marshal(value)
		if string(got) != string(expected) {
			t.Errorf("%s = %s, want %s", key, got, expected)
		}
	}
}

// storeTypes stores a run (101), a trail run under it (102), a strength
// session (201) and a mobility session (301), for the prompt's type list.
func storeTypes(t *testing.T, database *db.DB) {
	t.Helper()
	for _, activity := range []activities.Activity{
		{ID: 101, StartLocal: at("2026-12-03", "09:00:00"), TypeKey: "running", TypeID: 1, ParentTypeID: 17},
		{ID: 102, StartLocal: at("2026-12-03", "18:00:00"), TypeKey: "trail_running", TypeID: 6, ParentTypeID: 1},
		{ID: 201, StartLocal: at("2026-12-04", "18:00:00"), TypeKey: "strength_training", TypeID: 13, ParentTypeID: 29},
		{ID: 301, StartLocal: at("2026-12-05", "07:30:00"), TypeKey: "mobility", TypeID: 266, ParentTypeID: 29},
	} {
		addActivity(t, database, activity, `{}`)
	}
}

// openStore opens an empty database in testZone and closes it after the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return database
}

// listErrors returns the newest error rows of errorType.
func listErrors(t *testing.T, database *db.DB, errorType string, limit int) []errorlog.Error {
	t.Helper()
	got, err := errorlog.Recent(t.Context(), database.SQL(), errorType, limit)
	if err != nil {
		t.Fatalf("errorlog.Recent(%q, %d): %v", errorType, limit, err)
	}
	return got
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) {
	t.Helper()
	if spec.Description != description {
		t.Errorf("%s description = %q\nwant %q", spec.Name, spec.Description, description)
	}
	var got, want bytes.Buffer
	if err := json.Compact(&got, spec.Parameters); err != nil {
		t.Fatalf("%s parameters are not JSON: %v", spec.Name, err)
	}
	if err := json.Compact(&want, []byte(parameters)); err != nil {
		t.Fatalf("want parameters are not JSON: %v", err)
	}
	if got.String() != want.String() {
		t.Errorf("%s parameters = %s\nwant %s", spec.Name, got.String(), want.String())
	}
}

// fakeChat is a scripted ChatService. Zero value: not connected, no chats.
type fakeChat struct {
	mutex sync.Mutex

	connected bool
	chats     []chats.Chat
	rows      []chats.Message
	running   bool

	startErr, sendErr                        error
	chatsErr, chatErr, rowsErr, subscribeErr error

	// events is what Subscribe hands out.
	events chan chats.Event
	// endStreams is the feature's EndStreams, set by chatHandler.
	endStreams func()

	gotText      string
	gotChatID    int64
	gotAfter     int
	subscribed   int
	unsubscribed int
}

func (fake *fakeChat) Connected() bool { return fake.connected }

func (fake *fakeChat) Start(_ context.Context, text string) (chats.Chat, error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.gotText = text
	if fake.startErr != nil {
		return chats.Chat{}, fake.startErr
	}
	return fake.chats[0], nil
}

func (fake *fakeChat) Send(_ context.Context, chatID int64, text string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.gotChatID, fake.gotText = chatID, text
	return fake.sendErr
}

func (fake *fakeChat) Running(int64) bool { return fake.running }

func (fake *fakeChat) Subscribe(_ context.Context, chatID int64, afterSeq int) (<-chan chats.Event, func(), error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	if fake.subscribeErr != nil {
		return nil, nil, fake.subscribeErr
	}
	fake.gotChatID, fake.gotAfter = chatID, afterSeq
	fake.subscribed++
	return fake.events, func() {
		fake.mutex.Lock()
		defer fake.mutex.Unlock()
		fake.unsubscribed++
	}, nil
}

func (fake *fakeChat) Shutdown() {}

func (fake *fakeChat) GetChats(context.Context) ([]chats.Chat, error) {
	return fake.chats, fake.chatsErr
}

func (fake *fakeChat) GetChat(_ context.Context, id int64) (chats.Chat, error) {
	if fake.chatErr != nil {
		return chats.Chat{}, fake.chatErr
	}
	for _, found := range fake.chats {
		if found.ID == id {
			return found, nil
		}
	}
	return chats.Chat{}, db.ErrNotFound
}

func (fake *fakeChat) GetMessages(_ context.Context, _ int64, afterSeq int) ([]chats.Message, error) {
	var rows []chats.Message
	for _, row := range fake.rows {
		if row.Seq > afterSeq {
			rows = append(rows, row)
		}
	}
	return rows, fake.rowsErr
}

// chatHandler returns the chat routes over fake, called directly, without
// the server's login check.
func chatHandler(t *testing.T, fake *fakeChat) http.Handler {
	t.Helper()
	return routesOf(chats.NewFeatureWith(fake), fake)
}

// routesOf serves the feature's routes, and hands its EndStreams to fake.
func routesOf(feature *chats.Feature, fake *fakeChat) http.Handler {
	if fake != nil {
		fake.endStreams = feature.EndStreams
	}
	mux := http.NewServeMux()
	for pattern, handler := range feature.Routes() {
		mux.HandleFunc(pattern, handler)
	}
	return mux
}

func send(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func dataRequest(method, path string) *http.Request {
	return httptest.NewRequest(method, path, http.NoBody)
}

func dataRequestWithBody(method, path, body string) *http.Request {
	request := dataRequest(method, path)
	request.Body = io.NopCloser(strings.NewReader(body))
	return request
}

// post sends a JSON body.
func post(handler http.Handler, path, body string) *httptest.ResponseRecorder {
	return send(handler, dataRequestWithBody(http.MethodPost, path, body))
}

// decodeBody decodes the recorded JSON body into value.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, value any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), value); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}
}

// sseWriter is a ResponseWriter a test can read while the handler still runs.
type sseWriter struct {
	mutex   sync.Mutex
	header  http.Header
	status  int
	body    bytes.Buffer
	flushes int
	// deadlines are the write deadlines the handler set, in order.
	deadlines []time.Time
}

func newSSEWriter() *sseWriter { return &sseWriter{header: http.Header{}} }

func (writer *sseWriter) Header() http.Header { return writer.header }

func (writer *sseWriter) WriteHeader(status int) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	writer.status = status
}

func (writer *sseWriter) Write(data []byte) (int, error) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	return writer.body.Write(data)
}

func (writer *sseWriter) SetWriteDeadline(deadline time.Time) error {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	writer.deadlines = append(writer.deadlines, deadline)
	return nil
}

func (writer *sseWriter) Flush() {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	writer.flushes++
}

// text returns what was written so far.
func (writer *sseWriter) text() string {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.body.String()
}

// stream is one open stream request.
type stream struct {
	writer *sseWriter
	cancel context.CancelFunc
	done   chan struct{}
}

// openStream runs the stream request in a goroutine until cancel or the
// handler ends.
func openStream(t *testing.T, handler http.Handler, path string, headers ...string) *stream {
	ctx, cancel := context.WithCancel(t.Context())
	req := dataRequest(http.MethodGet, path).WithContext(ctx)
	for index := 0; index+1 < len(headers); index += 2 {
		req.Header.Set(headers[index], headers[index+1])
	}
	open := &stream{writer: newSSEWriter(), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(open.done)
		handler.ServeHTTP(open.writer, req)
	}()
	return open
}

// sseFrames returns the stream text split into its frames.
func sseFrames(text string) []string {
	var frames []string
	for frame := range strings.SplitSeq(text, "\n\n") {
		if frame != "" {
			frames = append(frames, frame)
		}
	}
	return frames
}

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
	mutex    sync.Mutex
	script   []step
	messages [][]llmconnector.Message
	tools    [][]llmconnector.Tool
}

func (model *fakeModel) Chat(ctx context.Context, messages []llmconnector.Message, tools []llmconnector.Tool) (llmconnector.Reply, error) {
	model.mutex.Lock()
	model.messages = append(model.messages, messages)
	model.tools = append(model.tools, tools)
	next := step{reply: llmconnector.Reply{Content: "ok"}}
	if len(model.script) > 0 {
		next, model.script = model.script[0], model.script[1:]
	}
	model.mutex.Unlock()
	if next.before != nil {
		next.before(ctx)
	}
	return next.reply, next.err
}

// calls returns the messages of every call so far.
func (model *fakeModel) calls() [][]llmconnector.Message {
	model.mutex.Lock()
	defer model.mutex.Unlock()
	return append([][]llmconnector.Message(nil), model.messages...)
}

// toolsOf returns the tools sent with call index.
func (model *fakeModel) toolsOf(index int) []llmconnector.Tool {
	model.mutex.Lock()
	defer model.mutex.Unlock()
	return model.tools[index]
}

// fakeSync reports a settable status. A hook set with once runs on the next
// Status call only.
type fakeSync struct {
	mutex  sync.Mutex
	status garminsync.Status
	hook   func()
}

func (fake *fakeSync) Status(context.Context) garminsync.Status {
	fake.mutex.Lock()
	status, hook := fake.status, fake.hook
	fake.hook = nil
	fake.mutex.Unlock()
	if hook != nil {
		hook()
	}
	return status
}

func (fake *fakeSync) set(status garminsync.Status) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.status = status
}

func (fake *fakeSync) once(hook func()) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hook = hook
}

// fakeWaker records, at each Wake, how many pieces were pending then.
type fakeWaker struct {
	t        *testing.T
	database *db.DB
	mutex    sync.Mutex
	pending  []int
}

func (waker *fakeWaker) Wake() {
	pieces, err := history.GetPendingPieces(waker.t.Context(), waker.database, testEmbedModel, 100)
	if err != nil {
		waker.t.Errorf("GetPendingPieces: %v", err)
	}
	waker.mutex.Lock()
	defer waker.mutex.Unlock()
	waker.pending = append(waker.pending, len(pieces))
}

// wakes returns the pending count seen at each Wake so far.
func (waker *fakeWaker) wakes() []int {
	waker.mutex.Lock()
	defer waker.mutex.Unlock()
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
	var mutex sync.Mutex
	moment := testNow
	return func() time.Time {
		mutex.Lock()
		defer mutex.Unlock()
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
	rows, err := chats.GetMessages(t.Context(), harness.database, chatID, 0)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	return rows
}

// onlyChat returns the id of the store's single chat.
func (harness *harness) onlyChat(ctx context.Context, t *testing.T) int64 {
	t.Helper()
	conversations, err := chats.GetChats(ctx, harness.database)
	if err != nil || len(conversations) != 1 {
		t.Errorf("GetChats = %v, %v; want one chat", conversations, err)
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
