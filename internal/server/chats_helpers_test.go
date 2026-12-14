package server_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// fakeChat is a scripted ChatService. Zero value: not connected, no chats.
type fakeChat struct {
	mu sync.Mutex

	connected bool
	chats     []chat.Chat
	rows      []chat.Message
	running   bool

	startErr, sendErr                        error
	chatsErr, chatErr, rowsErr, subscribeErr error

	// events is what Subscribe hands out; closing is what Closing returns.
	events  chan chat.Event
	closing chan struct{}

	gotText      string
	gotChatID    int64
	gotAfter     int
	subscribed   int
	unsubscribed int
}

func (fake *fakeChat) Connected() bool { return fake.connected }

func (fake *fakeChat) Start(_ context.Context, text string) (chat.Chat, error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.gotText = text
	if fake.startErr != nil {
		return chat.Chat{}, fake.startErr
	}
	return fake.chats[0], nil
}

func (fake *fakeChat) Send(_ context.Context, chatID int64, text string) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.gotChatID, fake.gotText = chatID, text
	return fake.sendErr
}

func (fake *fakeChat) Running(int64) bool { return fake.running }

func (fake *fakeChat) Subscribe(_ context.Context, chatID int64, afterSeq int) (<-chan chat.Event, func(), error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.subscribeErr != nil {
		return nil, nil, fake.subscribeErr
	}
	fake.gotChatID, fake.gotAfter = chatID, afterSeq
	fake.subscribed++
	return fake.events, func() {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.unsubscribed++
	}, nil
}

func (fake *fakeChat) Closing() <-chan struct{} { return fake.closing }

func (fake *fakeChat) EndStreams() {}

func (fake *fakeChat) Chats(context.Context) ([]chat.Chat, error) {
	return fake.chats, fake.chatsErr
}

func (fake *fakeChat) Chat(_ context.Context, id int64) (chat.Chat, error) {
	if fake.chatErr != nil {
		return chat.Chat{}, fake.chatErr
	}
	for _, found := range fake.chats {
		if found.ID == id {
			return found, nil
		}
	}
	return chat.Chat{}, db.ErrNotFound
}

func (fake *fakeChat) Messages(_ context.Context, _ int64, afterSeq int) ([]chat.Message, error) {
	var rows []chat.Message
	for _, row := range fake.rows {
		if row.Seq > afterSeq {
			rows = append(rows, row)
		}
	}
	return rows, fake.rowsErr
}

// chatHandler returns the app over fake, and a logged-in cookie.
func chatHandler(t *testing.T, fake *fakeChat) (http.Handler, *http.Cookie) {
	t.Helper()
	handler := server.New(testConfig(t), testFiles(), []server.Feature{server.ChatRoutes(fake)})
	return handler, loggedInCookie(t, handler)
}

// post sends a JSON body with the session cookie.
func post(handler http.Handler, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
	return do(handler, dataRequestWithBody(http.MethodPost, path, cookie, body))
}

// sseWriter is a ResponseWriter a test can read while the handler still runs.
type sseWriter struct {
	mu      sync.Mutex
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
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.status = status
}

func (writer *sseWriter) Write(data []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	return writer.body.Write(data)
}

func (writer *sseWriter) SetWriteDeadline(deadline time.Time) error {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.deadlines = append(writer.deadlines, deadline)
	return nil
}

func (writer *sseWriter) Flush() {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.flushes++
}

// text returns what was written so far.
func (writer *sseWriter) text() string {
	writer.mu.Lock()
	defer writer.mu.Unlock()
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
func openStream(t *testing.T, handler http.Handler, cookie *http.Cookie, path string, headers ...string) *stream {
	ctx, cancel := context.WithCancel(t.Context())
	req := dataRequest(http.MethodGet, path, cookie).WithContext(ctx)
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
