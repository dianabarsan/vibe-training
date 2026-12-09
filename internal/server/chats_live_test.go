package server_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llm"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
)

type answerModel struct{}

func (answerModel) Chat(context.Context, []llm.Message, []llm.Tool) (llm.Reply, error) {
	return llm.Reply{Content: "all good", Model: "test"}, nil
}

type idleSync struct{}

func (idleSync) Status(context.Context) garminsync.Status {
	return garminsync.Status{State: garminsync.StateIdle}
}

// liveChats returns the real chat service over a fresh store.
func liveChats(t *testing.T, model chat.Model) (*server.LiveChats, *store.Store) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	service := chat.NewService(db, model, chat.NewTools(db, time.UTC), idleSync{}, time.UTC, time.Now)
	t.Cleanup(func() {
		service.Shutdown()
		if err := db.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return server.NewLiveChats(service, db), db
}

// seqsOf returns the ids of the row frames in text.
func seqsOf(text string) []string {
	var seqs []string
	for _, frame := range sseFrames(text) {
		if strings.Contains(frame, "event: row") {
			seqs = append(seqs, strings.SplitN(frame, "\n", 2)[0])
		}
	}
	return seqs
}

func TestStreamTwoClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, _ := liveChats(t, answerModel{})
		handler := server.New(testConfig(t), testFiles(), &fakeData{}, live)
		cookie := loggedInCookie(t, handler)

		created := post(handler, cookie, "/api/chats", `{"text":"hi"}`)
		if created.Code != http.StatusCreated {
			t.Fatalf("POST /api/chats = %d %s", created.Code, created.Body)
		}
		tabA := openStream(handler, cookie, "/api/chats/1/stream")
		tabB := openStream(handler, cookie, "/api/chats/1/stream")
		synctest.Wait()
		if rec := post(handler, cookie, "/api/chats/1/messages", `{"text":"and more"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("send = %d %s", rec.Code, rec.Body)
		}
		synctest.Wait()
		reconnect := openStream(handler, cookie, "/api/chats/1/stream", lastEventIDHeader, "2")
		synctest.Wait()
		for _, open := range []*stream{tabA, tabB, reconnect} {
			open.cancel()
			<-open.done
		}

		wantAll := []string{"id: 1", "id: 2", "id: 3", "id: 4"}
		for name, open := range map[string]*stream{"tab A": tabA, "tab B": tabB} {
			if got := seqsOf(open.writer.text()); !equalStrings(got, wantAll) {
				t.Errorf("%s rows = %v, want %v once each", name, got, wantAll)
			}
		}
		if got := seqsOf(reconnect.writer.text()); !equalStrings(got, []string{"id: 3", "id: 4"}) {
			t.Errorf("reconnect rows = %v, want only those after 2", got)
		}
		if !strings.Contains(reconnect.writer.text(), `"running":false`) {
			t.Errorf("reconnect stream = %q, want the current turn state", reconnect.writer.text())
		}
	})
}

const lastEventIDHeader = "Last-Event-ID"

func equalStrings(got, want []string) bool {
	return strings.Join(got, ",") == strings.Join(want, ",")
}

func TestLiveChatsReads(t *testing.T) {
	live, db := liveChats(t, nil)
	first, _, err := db.CreateChat(
		t.Context(),
		"T",
		store.Message{Turn: 1, Role: "user", Content: "hi", CreatedAt: chatStart},
	)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	failureID, err := db.RecordError(t.Context(), store.Error{At: chatStart, Type: "tool", Message: "boom"})
	if err != nil {
		t.Fatalf("RecordError: %v", err)
	}

	if chats, err := live.Chats(t.Context()); err != nil || len(chats) != 1 {
		t.Errorf("Chats = %v, %v", chats, err)
	}
	if got, err := live.Chat(t.Context(), first.ID); err != nil || got.Title != "T" {
		t.Errorf("Chat = %v, %v", got, err)
	}
	if rows, err := live.Messages(t.Context(), first.ID, 0); err != nil || len(rows) != 1 {
		t.Errorf("Messages = %v, %v", rows, err)
	}
	if got, err := live.ErrorMessage(t.Context(), failureID); err != nil || got != "boom" {
		t.Errorf("ErrorMessage = %q, %v", got, err)
	}
	if _, err := live.Start(t.Context(), "hi"); !errors.Is(err, chat.ErrNotConnected) {
		t.Errorf("Start without a model = %v, want ErrNotConnected", err)
	}
}

func TestEndStreams(t *testing.T) {
	live, _ := liveChats(t, nil)
	select {
	case <-live.Closing():
		t.Fatal("Closing is closed before EndStreams")
	default:
	}
	live.EndStreams()
	live.EndStreams()
	select {
	case <-live.Closing():
	default:
		t.Error("Closing is open after EndStreams")
	}
}
