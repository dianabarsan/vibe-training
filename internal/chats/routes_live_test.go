package chats_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

type answerModel struct{}

func (answerModel) Chat(context.Context, []llmconnector.Message, []llmconnector.Tool) (llmconnector.Reply, error) {
	return llmconnector.Reply{Content: "all good", Model: "test"}, nil
}

type idleSync struct{}

func (idleSync) Status(context.Context) garminsync.Status {
	return garminsync.Status{State: garminsync.StateIdle}
}

// liveChats returns the real chat feature and service over a fresh store.
func liveChats(t *testing.T, model chats.Model) (*chats.Feature, *chats.Service, *db.DB) {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	// These tests never search, so the tools get no searcher.
	tools := chats.NewTools(
		database,
		time.UTC,
		time.Now,
		nil,
		0,
	).List()
	service := chats.NewService(
		database,
		model,
		tools,
		idleSync{},
		nil,
		time.UTC,
		time.Now,
	)
	t.Cleanup(func() {
		service.Shutdown()
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return chats.NewFeatureWith(service), service, database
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
		feature, _, _ := liveChats(t, answerModel{})
		handler := routesOf(feature, nil)

		created := post(handler, "/api/chats", `{"text":"hi"}`)
		if created.Code != http.StatusCreated {
			t.Fatalf("POST /api/chats = %d %s", created.Code, created.Body)
		}
		tabA := openStream(t, handler, "/api/chats/1/stream")
		tabB := openStream(t, handler, "/api/chats/1/stream")
		synctest.Wait()
		if rec := post(handler, "/api/chats/1/messages", `{"text":"and more"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("send = %d %s", rec.Code, rec.Body)
		}
		synctest.Wait()
		reconnect := openStream(t, handler, "/api/chats/1/stream", lastEventIDHeader, "2")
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
	_, live, database := liveChats(t, nil)
	first, _, err := chats.CreateChat(
		t.Context(), database,
		"T",
		chats.Message{Turn: 1, Role: "user", Content: "hi", CreatedAt: routeStart},
	)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}

	if conversations, err := live.Chats(t.Context()); err != nil || len(conversations) != 1 {
		t.Errorf("Chats = %v, %v", conversations, err)
	}
	if got, err := live.Chat(t.Context(), first.ID); err != nil || got.Title != "T" {
		t.Errorf("Chat = %v, %v", got, err)
	}
	if rows, err := live.Messages(t.Context(), first.ID, 0); err != nil || len(rows) != 1 {
		t.Errorf("Messages = %v, %v", rows, err)
	}
	if _, err := live.Start(t.Context(), "hi"); !errors.Is(err, chats.ErrNotConnected) {
		t.Errorf("Start without a model = %v, want ErrNotConnected", err)
	}
}

func TestEndStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feature, _, database := liveChats(t, nil)
		if _, _, err := chats.CreateChat(t.Context(), database, "T", chats.Message{Turn: 1, Role: "user", CreatedAt: routeStart}); err != nil {
			t.Fatalf("CreateChat: %v", err)
		}
		handler := routesOf(feature, nil)
		open := openStream(t, handler, "/api/chats/1/stream")
		synctest.Wait()

		feature.EndStreams()
		feature.EndStreams() // a second call must not panic
		<-open.done

		late := openStream(t, handler, "/api/chats/1/stream")
		<-late.done
		open.cancel()
		late.cancel()
	})
}
