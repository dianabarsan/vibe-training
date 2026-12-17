package chats_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestStartTitle(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"short text is the title", "  How did I sleep?  ", "How did I sleep?"},
		{"spaces and new lines collapse", "Sleep\n\nand   HRV", "Sleep and HRV"},
		{"long text is cut at a word", strings.Repeat("word ", 11) + "breaking", strings.TrimSpace(strings.Repeat("word ", 11))},
		{"exactly 60 characters stay", strings.Repeat("a", 60), strings.Repeat("a", 60)},
		{"a long word is cut at 60", strings.Repeat("é", 70), strings.Repeat("é", 60)},
		{"a word ending at 60 stays", strings.Repeat("abcd ", 11) + "abcde fgh", strings.Repeat("abcd ", 11) + "abcde"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t)

				started := harness.start(t, test.text)

				if started.Title != test.want {
					t.Errorf("title = %q, want %q", started.Title, test.want)
				}
				if rows := harness.rows(t, started.ID); rows[0].Content != test.text {
					t.Errorf("first row = %q, want the text as sent", rows[0].Content)
				}
			})
		})
	}
}

func TestSendChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		started := harness.start(t, "hi")
		tests := []struct {
			name   string
			chatID int64
			text   string
			want   error
		}{
			{"empty", started.ID, "", chats.ErrTextEmpty},
			{"whitespace only", started.ID, " \n\t ", chats.ErrTextEmpty},
			{"one past the limit", started.ID, strings.Repeat("é", 8001), chats.ErrTextTooLong},
			{"unknown chat", started.ID + 1, "hi", db.ErrNotFound},
		}
		for _, test := range tests {
			if err := harness.service.Send(t.Context(), test.chatID, test.text); !errors.Is(err, test.want) {
				t.Errorf("%s: Send = %v, want %v", test.name, err, test.want)
			}
			if test.chatID != started.ID {
				continue
			}
			if _, err := harness.service.Start(t.Context(), test.text); !errors.Is(err, test.want) {
				t.Errorf("%s: Start = %v, want %v", test.name, err, test.want)
			}
		}
		harness.send(t, started.ID, strings.Repeat("é", 8000))
		if rows := harness.rows(t, started.ID); len(rows) != 4 {
			t.Errorf("rows = %d, want 4: only the 8,000-character message was saved", len(rows))
		}
	})
}

func TestNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, database := newTools(t)
		service := chats.NewService(database, nil, toolList(database, &fakeSearcher{}, testCutoff), &fakeSync{}, nil, testZone, steppingClock())
		t.Cleanup(service.Shutdown)

		if service.Connected() {
			t.Error("Connected without a model")
		}
		if _, err := service.Start(t.Context(), "hi"); !errors.Is(err, chats.ErrNotConnected) {
			t.Errorf("Start = %v, want ErrNotConnected", err)
		}
		if err := service.Send(t.Context(), 1, "hi"); !errors.Is(err, chats.ErrNotConnected) {
			t.Errorf("Send = %v, want ErrNotConnected", err)
		}
		if conversations, err := chats.GetChats(t.Context(), database); err != nil || len(conversations) != 0 {
			t.Errorf("GetChats = %v, %v; want none", conversations, err)
		}
	})
}

func TestConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if !newHarness(t).service.Connected() {
			t.Error("not Connected with a model")
		}
	})
}

// TestChatSaveWakes checks the service wakes the embedder after each saved
// row, once the row and its piece are stored (Review Focus 5).
func TestChatSaveWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: answer("first")}, step{reply: answer("second")})

		started := harness.start(t, "hi")
		harness.send(t, started.ID, "again")

		if got := harness.waker.wakes(); !slices.Equal(got, []int{1, 2, 3, 4}) {
			t.Errorf("pending at each wake = %v, want 1, 2, 3, 4", got)
		}
	})
}

func TestStartStoreFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		closeStore(t, harness.database)

		if _, err := harness.service.Start(t.Context(), "hi"); err == nil {
			t.Error("Start with a closed store: want an error")
		}
		if err := harness.service.Send(t.Context(), 1, "hi"); err == nil || errors.Is(err, db.ErrNotFound) {
			t.Errorf("Send with a closed store = %v, want a store error", err)
		}
	})
}

// closeStore closes db early; the cleanup's second close is harmless.
func closeStore(t *testing.T, database *db.DB) {
	t.Helper()
	if err := database.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
}

func TestRunningDuringTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		release := make(chan struct{})
		harness.model.script = []step{{reply: answer("done"), before: func(context.Context) { <-release }}}

		started, err := harness.service.Start(t.Context(), "hi")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if !harness.service.Running(started.ID) {
			t.Error("Running = false during the turn")
		}
		close(release)
		harness.waitIdle(t, started.ID)
		if harness.service.Running(started.ID) || harness.service.Running(started.ID+1) {
			t.Error("Running = true after the turn or for an unknown chat")
		}
	})
}

func TestShutdownStopsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		called := make(chan struct{})
		harness.model.script = []step{{
			before: func(ctx context.Context) {
				close(called)
				<-ctx.Done()
			},
			err: context.Canceled,
		}}
		started, err := harness.service.Start(t.Context(), "hi")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		events, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 0)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()
		<-called

		harness.service.Shutdown()

		drain(t, events)
		if rows := harness.rows(t, started.ID); len(rows) != 1 {
			t.Errorf("rows = %v, want only the user row", rowRoles(rows))
		}
		if recorded := harness.errorsOf(t, "model"); len(recorded) != 0 {
			t.Errorf("errors = %+v, want none", recorded)
		}
		if harness.service.Running(started.ID) {
			t.Error("Running after Shutdown")
		}
		if _, err := harness.service.Start(t.Context(), "later"); err != nil {
			t.Errorf("Start after Shutdown = %v; the row is saved, no turn runs", err)
		}
	})
}

// drain reads events until the stream closes and returns them.
func drain(t *testing.T, events <-chan chats.Event) []chats.Event {
	t.Helper()
	var seen []chats.Event
	for {
		select {
		case event, open := <-events:
			if !open {
				return seen
			}
			seen = append(seen, event)
		case <-time.After(turnTimeout):
			t.Fatal("stream not closed in time")
		}
	}
}

func TestReplayFillsMissingToolResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: answer("sorry, again")})
		chatID := storeInterruptedChat(t, harness.database)

		harness.send(t, chatID, "again")

		call := harness.model.calls()[0]
		if got := roles(call); !slices.Equal(got, []string{"system", "user", "assistant", "tool", "tool", "user"}) {
			t.Fatalf("replay roles = %v", got)
		}
		if call[3].ToolCallID != "call_1" || call[3].Content != `{
  "nights": []
}` {
			t.Errorf("stored result = %+v", call[3])
		}
		if call[4].ToolCallID != "call_2" || call[4].Content != `{"error": "interrupted"}` {
			t.Errorf("filled result = %+v, want the interrupted fill for call_2", call[4])
		}
		if rows := harness.rows(t, chatID); len(rows) != 5 || rows[3].Turn != 2 {
			t.Errorf("rows = %v, want the fill not saved and the new message in turn 2", rowRoles(rows))
		}
	})
}

// storeInterruptedChat stores a chat whose server stopped between an
// assistant row with two tool calls and the second tool row.
func storeInterruptedChat(t *testing.T, database *db.DB) int64 {
	t.Helper()
	started, _, err := chats.CreateChat(t.Context(), database, "sleep", chats.Message{Role: "user", Content: "sleep?", CreatedAt: testNow})
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	calls := `[{"id":"call_1","type":"function","function":{"name":"get_sleep","arguments":"{}"}},` +
		`{"id":"call_2","type":"function","function":{"name":"get_hrv","arguments":"{}"}}]`
	for _, row := range []chats.Message{
		{ChatID: started.ID, Turn: 1, Round: 1, Role: "assistant", ToolCalls: calls, CreatedAt: testNow},
		{
			ChatID:     started.ID,
			Turn:       1,
			Round:      1,
			Role:       "tool",
			ToolCallID: "call_1",
			ToolName:   "get_sleep",
			Content: `{
  "nights": []
}`,
			CreatedAt: testNow,
		},
	} {
		if _, err := chats.AddMessage(t.Context(), database, row); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}
	return started.ID
}

func TestReplayBadToolCallsEndsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		started, _, err := chats.CreateChat(t.Context(), harness.database, "x", chats.Message{Role: "user", Content: "x", CreatedAt: testNow})
		if err != nil {
			t.Fatalf("CreateChat: %v", err)
		}
		broken := chats.Message{ChatID: started.ID, Turn: 1, Role: "assistant", ToolCalls: "not json", CreatedAt: testNow}
		if _, err := chats.AddMessage(t.Context(), harness.database, broken); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}

		harness.send(t, started.ID, "again")

		if calls := len(harness.model.calls()); calls != 0 {
			t.Errorf("model calls = %d, want none when the chat can't be replayed", calls)
		}
	})
}
