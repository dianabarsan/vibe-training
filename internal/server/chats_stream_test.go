package server_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
)

const heartbeatEvery = 25 * time.Second

func rowEvent(seq int, role, content string) chat.Event {
	return chat.Event{
		Kind: chat.EventRow,
		Row:  &db.Message{ID: int64(100 + seq), Seq: seq, Turn: 1, Role: role, Content: content, CreatedAt: chatStart},
	}
}

func turnEvent(running bool) chat.Event {
	return chat.Event{Kind: chat.EventTurn, Running: running}
}

// streamFake returns a fake with chat 1 and events already queued.
func streamFake(events ...chat.Event) *fakeChat {
	queue := make(chan chat.Event, len(events)+4)
	for _, event := range events {
		queue <- event
	}
	return &fakeChat{chats: sampleChats(), events: queue, closing: make(chan struct{})}
}

func TestStreamEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := streamFake(
			rowEvent(4, "user", "hi"),
			turnEvent(true),
			rowEvent(5, "assistant", "hello"),
			turnEvent(false),
		)
		handler, cookie := chatHandler(t, fake)

		open := openStream(t, handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		open.cancel()
		<-open.done

		if open.writer.header.Get("Content-Type") != "text/event-stream" ||
			open.writer.header.Get("Cache-Control") != "no-cache" {
			t.Errorf("headers = %v", open.writer.header)
		}
		checkFrames(t, sseFrames(open.writer.text()))
		if fake.gotChatID != 1 || fake.gotAfter != 0 || fake.subscribed != 1 || fake.unsubscribed != 1 {
			t.Errorf("subscribe chat %d after %d, %d subscribed, %d unsubscribed", fake.gotChatID, fake.gotAfter, fake.subscribed, fake.unsubscribed)
		}
	})
}

// checkFrames checks the four frames of TestStreamEvents: rows carry their seq
// as the event id, turns carry running, and nothing else (no waiting event).
func checkFrames(t *testing.T, frames []string) {
	t.Helper()
	wantStart := []string{
		"id: 4\nevent: row\ndata: {",
		"event: turn\ndata: {\"running\":true}",
		"id: 5\nevent: row\ndata: {",
		"event: turn\ndata: {\"running\":false}",
	}
	if len(frames) != len(wantStart) {
		t.Fatalf("frames = %q, want %d", frames, len(wantStart))
	}
	for index, want := range wantStart {
		if !strings.HasPrefix(frames[index], want) {
			t.Errorf("frame %d = %q, want prefix %q", index, frames[index], want)
		}
	}
	if !strings.Contains(frames[2], `"content":"hello"`) {
		t.Errorf("row frame = %q", frames[2])
	}
}

func TestStreamRowCarriesErrorMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		event := chat.Event{Kind: chat.EventRow, Row: &chatRows()[2]}
		fake := streamFake(event)
		handler, cookie := chatHandler(t, fake)

		open := openStream(t, handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		open.cancel()
		<-open.done

		text := open.writer.text()
		if !strings.Contains(text, `"error_message":"bad range"`) || strings.Contains(text, `"content"`) {
			t.Errorf("stream = %q, want error_message and no content", text)
		}
	})
}

func TestStreamResume(t *testing.T) {
	for _, test := range []struct {
		name    string
		query   string
		headers []string
		want    int
	}{
		{"first open", "", nil, 0},
		{"after query", "?after=3", nil, 3},
		{"Last-Event-ID", "", []string{"Last-Event-ID", "3"}, 3},
		{"header wins", "?after=1", []string{"Last-Event-ID", "3"}, 3},
	} {
		synctest.Test(t, func(t *testing.T) {
			fake := streamFake()
			handler, cookie := chatHandler(t, fake)

			open := openStream(t, handler, cookie, "/api/chats/1/stream"+test.query, test.headers...)
			synctest.Wait()
			open.cancel()
			<-open.done

			if fake.gotAfter != test.want {
				t.Errorf("%s: Subscribe after %d, want %d", test.name, fake.gotAfter, test.want)
			}
		})
	}
}

func TestStreamRefusals(t *testing.T) {
	for _, test := range []struct {
		name    string
		path    string
		headers []string
		fake    *fakeChat
		want    int
	}{
		{"unknown chat", "/api/chats/9/stream", nil, streamFake(), http.StatusNotFound},
		{"bad id", "/api/chats/x/stream", nil, streamFake(), http.StatusBadRequest},
		{"bad after", "/api/chats/1/stream?after=x", nil, streamFake(), http.StatusBadRequest},
		{"negative after", "/api/chats/1/stream?after=-1", nil, streamFake(), http.StatusBadRequest},
		{"bad Last-Event-ID", "/api/chats/1/stream", []string{"Last-Event-ID", "x"}, streamFake(), http.StatusBadRequest},
		{"chat read failure", "/api/chats/1/stream", nil, &fakeChat{chatErr: errors.New("disk")}, http.StatusInternalServerError},
	} {
		handler, cookie := chatHandler(t, test.fake)
		req := dataRequest("GET", test.path, cookie)
		for index := 0; index+1 < len(test.headers); index += 2 {
			req.Header.Set(test.headers[index], test.headers[index+1])
		}
		if rec := do(handler, req); rec.Code != test.want {
			t.Errorf("%s: %d %s, want %d", test.name, rec.Code, rec.Body, test.want)
		}
		if test.fake.subscribed != 0 {
			t.Errorf("%s: subscribed anyway", test.name)
		}
	}
}

func TestStreamSubscribeFailureAnswers500(t *testing.T) {
	fake := streamFake()
	fake.subscribeErr = errors.New("disk")
	handler, cookie := chatHandler(t, fake)

	rec := do(handler, dataRequest("GET", "/api/chats/1/stream", cookie))

	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Content-Type") == "text/event-stream" {
		t.Errorf("stream = %d %s, want 500 and no event stream", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestStreamHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, cookie := chatHandler(t, streamFake())
		open := openStream(t, handler, cookie, "/api/chats/1/stream")

		time.Sleep(heartbeatEvery - time.Second)
		synctest.Wait()
		if text := open.writer.text(); text != "" {
			t.Fatalf("stream before the heartbeat = %q, want nothing", text)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		time.Sleep(heartbeatEvery)
		synctest.Wait()
		open.cancel()
		<-open.done

		if got := open.writer.text(); got != ": heartbeat\n\n: heartbeat\n\n" {
			t.Errorf("stream = %q, want two heartbeat comments", got)
		}
	})
}

func TestStreamEnds(t *testing.T) {
	for _, test := range []struct {
		name string
		end  func(open *stream, fake *fakeChat)
	}{
		{"client leaves", func(open *stream, _ *fakeChat) { open.cancel() }},
		{"server shuts down", func(_ *stream, fake *fakeChat) { close(fake.closing) }},
		{"chat stream closes", func(_ *stream, fake *fakeChat) { close(fake.events) }},
	} {
		synctest.Test(t, func(t *testing.T) {
			fake := streamFake()
			handler, cookie := chatHandler(t, fake)
			open := openStream(t, handler, cookie, "/api/chats/1/stream")
			synctest.Wait()

			test.end(open, fake)
			<-open.done

			if fake.unsubscribed != 1 {
				t.Errorf("%s: unsubscribed %d times, want 1", test.name, fake.unsubscribed)
			}
			open.cancel()
		})
	}
}

func TestStreamFlushesEachFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := streamFake(rowEvent(1, "user", "a"), rowEvent(2, "assistant", "b"))
		handler, cookie := chatHandler(t, fake)
		open := openStream(t, handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		open.cancel()
		<-open.done

		open.writer.mu.Lock()
		defer open.writer.mu.Unlock()
		if open.writer.flushes < 3 {
			t.Errorf("flushes = %d, want one for the headers and one per frame", open.writer.flushes)
		}
	})
}

func TestStreamFrameShape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := streamFake(rowEvent(2, "user", "line one\nline two"))
		handler, cookie := chatHandler(t, fake)
		open := openStream(t, handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		open.cancel()
		<-open.done

		frames := sseFrames(open.writer.text())
		if len(frames) != 1 || len(strings.Split(frames[0], "\n")) != 3 {
			t.Errorf("frames = %q, want one frame of 3 lines (newlines in content are escaped)", frames)
		}
		if !slices.Contains(strings.Split(frames[0], "\n"), "event: row") {
			t.Errorf("frame = %q", frames[0])
		}
	})
}

func TestStreamSetsDeadlinePerFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := streamFake(rowEvent(1, "user", "a"))
		handler, cookie := chatHandler(t, fake)
		open := openStream(t, handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		time.Sleep(heartbeatEvery)
		synctest.Wait()
		open.cancel()
		<-open.done

		open.writer.mu.Lock()
		defer open.writer.mu.Unlock()
		// One for the headers, one for the row, one for the heartbeat.
		if len(open.writer.deadlines) != 3 {
			t.Fatalf("deadlines = %v, want 3", open.writer.deadlines)
		}
		for _, deadline := range open.writer.deadlines {
			if deadline.IsZero() {
				t.Errorf("a frame was written with no deadline")
			}
		}
	})
}
