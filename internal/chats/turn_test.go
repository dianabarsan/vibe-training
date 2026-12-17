package chats_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

func TestTurnAnswersWithoutTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: answer("hi")}, step{reply: answer("fine")})
		started := harness.start(t, "hello")
		events, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 2)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()
		if event := nextEvent(t, events); event.Type != chats.EventTurn || event.Running {
			t.Fatalf("first event = %+v, want turn not running", event)
		}

		if err := harness.service.Send(t.Context(), started.ID, "how are you"); err != nil {
			t.Fatalf("Send: %v", err)
		}
		var eventTypes []string
		for len(eventTypes) < 4 {
			event := nextEvent(t, events)
			eventType := event.Type
			if event.Type == chats.EventTurn {
				eventType += map[bool]string{true: " on", false: " off"}[event.Running]
			} else {
				eventType += " " + event.Row.Role
			}
			eventTypes = append(eventTypes, eventType)
		}
		want := []string{"row user", "turn on", "row assistant", "turn off"}
		if !slices.Equal(eventTypes, want) {
			t.Errorf("events = %v, want %v", eventTypes, want)
		}
		rows := harness.rows(t, started.ID)
		if got := rowRoles(rows); !slices.Equal(got, []string{"user/1", "assistant/1", "user/2", "assistant/2"}) {
			t.Errorf("rows = %v", got)
		}
		if last := rows[3]; last.Content != "fine" || last.Model != "test-model" || last.Round != 1 {
			t.Errorf("reply row = %+v, want content fine, model test-model, round 1", last)
		}
	})
}

func TestTurnRunsTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		twoCalls := llmconnector.Reply{
			Content: "looking",
			ToolCalls: []llmconnector.ToolCall{
				{ID: "call_1", Name: "get_sleep", Arguments: sleepRange},
				{ID: "call_2", Name: "get_hrv", Arguments: sleepRange},
			},
			TokensIn:  10,
			TokensOut: 3,
		}
		harness := newHarness(t, step{reply: twoCalls}, step{reply: answer("slept well")})

		started := harness.start(t, "how did I sleep")

		rows := harness.rows(t, started.ID)
		if got := rowRoles(rows); !slices.Equal(got, []string{"user/1", "assistant/1", "tool/1", "tool/1", "assistant/1"}) {
			t.Fatalf("rows = %v", got)
		}
		if rows[1].ToolCalls == "" || rows[1].Content != "looking" || rows[1].TokensIn != 10 || rows[1].TokensOut != 3 {
			t.Errorf("assistant row = %+v", rows[1])
		}
		for index, name := range []string{"get_sleep", "get_hrv"} {
			row := rows[2+index]
			if row.ToolName != name || row.ToolArgs != sleepRange || row.DurationMS != 250 || row.IsError || row.Round != 1 {
				t.Errorf("tool row %d = %+v, want %s with 250 ms", index, row, name)
			}
		}
		if rows[4].Round != 2 || rows[4].Content != "slept well" {
			t.Errorf("reply row = %+v, want round 2", rows[4])
		}
		second := harness.model.calls()[1]
		if got := roles(second); !slices.Equal(got, []string{"system", "user", "assistant", "tool", "tool"}) {
			t.Fatalf("second call roles = %v", got)
		}
		if len(second[2].ToolCalls) != 2 || second[2].ToolCalls[1] != twoCalls.ToolCalls[1] {
			t.Errorf("replayed tool calls = %+v", second[2].ToolCalls)
		}
		if second[3].ToolCallID != "call_1" || second[4].ToolCallID != "call_2" || second[3].Content != rows[2].Content {
			t.Errorf("replayed tool results = %+v", second[3:])
		}
	})
}

func TestTurnStoresToolCallsAsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: toolCall("call_1", "get_sleep", sleepRange)})

		started := harness.start(t, "sleep?")

		var stored []map[string]any
		if err := json.Unmarshal([]byte(harness.rows(t, started.ID)[1].ToolCalls), &stored); err != nil {
			t.Fatalf("tool_calls: %v", err)
		}
		want := map[string]any{"name": "get_sleep", "arguments": sleepRange}
		if len(stored) != 1 || stored[0]["id"] != "call_1" || stored[0]["type"] != "function" ||
			!mapsEqual(stored[0]["function"], want) {
			t.Errorf("tool_calls = %v", stored)
		}
	})
}

// mapsEqual reports whether value is a JSON object equal to want.
func mapsEqual(value any, want map[string]any) bool {
	object, ok := value.(map[string]any)
	if !ok || len(object) != len(want) {
		return false
	}
	for key, wanted := range want {
		if object[key] != wanted {
			return false
		}
	}
	return true
}

func TestTurnRoundCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var script []step
		for range 9 {
			script = append(script, step{reply: toolCall("call", "get_sleep", sleepRange)})
		}
		harness := newHarness(t, script...)

		started := harness.start(t, "loop")

		calls := harness.model.calls()
		if len(calls) != 9 {
			t.Fatalf("model calls = %d, want 9", len(calls))
		}
		last := calls[8][len(calls[8])-1]
		if last.Role != "system" || last.Content != "You have used the 8 tool rounds this turn allows. Answer now with what you have." {
			t.Errorf("last message of call 9 = %+v", last)
		}
		if strings.Contains(calls[7][len(calls[7])-1].Content, "8 tool rounds") || len(harness.model.toolsOf(8)) == 0 {
			t.Error("only call 9 gets the cap message, and it still gets the tools")
		}
		rows := harness.rows(t, started.ID)
		if len(rows) != 19 || rows[18].Role != "tool" || rows[17].Round != 9 {
			t.Fatalf("rows = %v, want 9 rounds ending with a tool row", rowRoles(rows))
		}
		capped := harness.errorsOf(t, "model")
		if len(capped) != 1 || capped[0].Code != "round_cap" || capped[0].LinkID != rows[15].ID || rows[15].Round != 8 {
			t.Errorf("errors = %+v, want one round_cap linked to the round-8 assistant row %d", capped, rows[15].ID)
		}
	})
}

func TestTurnRoundCapAnsweredStillLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var script []step
		for range 8 {
			script = append(script, step{reply: toolCall("call", "get_sleep", sleepRange)})
		}
		script = append(script, step{reply: answer("done")})
		harness := newHarness(t, script...)

		started := harness.start(t, "loop")

		if calls := harness.model.calls(); len(calls) != 9 {
			t.Fatalf("model calls = %d, want 9", len(calls))
		}
		rows := harness.rows(t, started.ID)
		last := rows[len(rows)-1]
		if last.Role != "assistant" || last.Content != "done" || last.Round != 9 {
			t.Fatalf("last row = %+v, want the answer at round 9", last)
		}
		capped := harness.errorsOf(t, "model")
		if len(capped) != 1 || capped[0].Code != "round_cap" || capped[0].LinkID != rows[15].ID {
			t.Errorf("errors = %+v, want one round_cap linked to the round-8 assistant row %d", capped, rows[15].ID)
		}
	})
}

func TestMessageMidTurnStartsNewTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		twoCalls := llmconnector.Reply{ToolCalls: []llmconnector.ToolCall{
			{ID: "call_1", Name: "get_sleep", Arguments: sleepRange},
			{ID: "call_2", Name: "get_hrv", Arguments: sleepRange},
		}}
		harness.model.script = []step{
			{
				reply: twoCalls,
				before: func(ctx context.Context) {
					// The next status read is the first tool row's: the message arrives during the tool run.
					harness.sync.once(func() { sendNow(ctx, t, harness, "also my HRV") })
				},
			},
			{reply: answer("both")},
		}

		started := harness.start(t, "sleep?")

		rows := harness.rows(t, started.ID)
		want := []string{"user/1", "assistant/1", "user/2", "tool/1", "tool/1", "assistant/2"}
		if got := rowRoles(rows); !slices.Equal(got, want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		calls := harness.model.calls()
		if len(calls) != 2 {
			t.Fatalf("model calls = %d, want 2", len(calls))
		}
		if got := roles(calls[1]); !slices.Equal(got, []string{"system", "user", "assistant", "tool", "tool", "user"}) {
			t.Errorf("turn 2 call roles = %v, want the tool results before the new message", got)
		}
		if rows[5].Round != 1 {
			t.Errorf("turn 2 reply round = %d, want 1", rows[5].Round)
		}
	})
}

// sendNow sends text to the harness's only chat without waiting.
func sendNow(ctx context.Context, t *testing.T, harness *harness, text string) {
	if err := harness.service.Send(ctx, harness.onlyChat(ctx, t), text); err != nil {
		t.Errorf("Send: %v", err)
	}
}

func TestMessageDuringModelCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(ctx context.Context) {
					sendNow(ctx, t, harness, "and yesterday?")
				},
			},
			{reply: answer("here")},
		}

		started := harness.start(t, "sleep?")

		want := []string{"user/1", "user/2", "assistant/1", "tool/1", "assistant/2"}
		if got := rowRoles(harness.rows(t, started.ID)); !slices.Equal(got, want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		calls := harness.model.calls()
		if len(calls) != 2 {
			t.Fatalf("model calls = %d, want 2", len(calls))
		}
		turnTwo := calls[1]
		if got := roles(turnTwo); !slices.Equal(got, []string{"system", "user", "assistant", "tool", "user"}) {
			t.Errorf("turn 2 call roles = %v", got)
		}
		if turnTwo[len(turnTwo)-1].Content != "and yesterday?" {
			t.Errorf("turn 2 ends with %+v", turnTwo[len(turnTwo)-1])
		}
	})
}

func TestMessageBetweenRoundsWaitsForNextTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(ctx context.Context) {
					// Status reads after this call: the tool row's, then round 2's. The
					// message arrives on round 2's, after the turn checked for one.
					harness.sync.once(func() {
						harness.sync.once(func() { sendNow(ctx, t, harness, "also my HRV") })
					})
				},
			},
			{reply: answer("slept well")},
		}

		started := harness.start(t, "sleep?")

		want := []string{"user/1", "assistant/1", "tool/1", "user/2", "assistant/1", "assistant/2"}
		if got := rowRoles(harness.rows(t, started.ID)); !slices.Equal(got, want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		calls := harness.model.calls()
		if len(calls) != 3 {
			t.Fatalf("model calls = %d, want 3", len(calls))
		}
		if got := roles(calls[1]); !slices.Equal(got, []string{"system", "user", "assistant", "tool"}) {
			t.Errorf("turn 1 round 2 call roles = %v, want no turn 2 message", got)
		}
		turnTwo := calls[2]
		if got := roles(turnTwo); !slices.Equal(got, []string{"system", "user", "assistant", "tool", "assistant", "user"}) {
			t.Errorf("turn 2 call roles = %v, want turn 1's rows before the new message", got)
		}
		if last := turnTwo[len(turnTwo)-1]; last.Content != "also my HRV" {
			t.Errorf("turn 2 ends with %+v", last)
		}
	})
}

func TestFinalReplyEndsTurnBeforeChained(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.model.script = []step{
			{reply: answer("first"), before: func(ctx context.Context) { sendNow(ctx, t, harness, "second") }},
			{reply: answer("second answer")},
		}

		started := harness.start(t, "first?")

		want := []string{"user/1", "user/2", "assistant/1", "assistant/2"}
		if got := rowRoles(harness.rows(t, started.ID)); !slices.Equal(got, want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		if got := roles(harness.model.calls()[1]); !slices.Equal(got, []string{"system", "user", "assistant", "user"}) {
			t.Errorf("turn 2 call roles = %v, want turn 1's reply before the new message", got)
		}
	})
}

func TestModelErrorSavesErrorRow(t *testing.T) {
	tests := []struct {
		name, code, detail string
		err                error
	}{
		{
			"provider error keeps status and body",
			"http_429",
			`{"error":"slow"}`,
			&llmconnector.ProviderError{Status: 429, Message: "slow down", Body: `{"error":"slow"}`},
		},
		{"timeout", "timeout", "", errors.Join(errors.New("call model"), context.DeadlineExceeded)},
		{"other failure has no code", "", "", errors.New("connection refused")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, step{err: test.err})

				started := harness.start(t, "hi")

				rows := harness.rows(t, started.ID)
				if len(rows) != 2 || !rows[1].IsError || rows[1].Role != "assistant" || rows[1].ErrorID == 0 {
					t.Fatalf("rows = %+v, want user and an error assistant row", rows)
				}
				recorded := harness.errorsOf(t, "model")
				if len(recorded) != 1 || recorded[0].LinkID != rows[1].ID || recorded[0].Code != test.code ||
					recorded[0].Message != test.err.Error() || recorded[0].Detail != test.detail {
					t.Errorf("errors = %+v, want code %q linked to %d", recorded, test.code, rows[1].ID)
				}
				if calls := len(harness.model.calls()); calls != 1 {
					t.Errorf("model calls = %d, want 1 (no retry)", calls)
				}
			})
		})
	}
}

func TestEmptyReplySavesErrorRow(t *testing.T) {
	for _, content := range []string{"", " \n\t"} {
		synctest.Test(t, func(t *testing.T) {
			harness := newHarness(t, step{reply: answer(content)})

			started := harness.start(t, "hi")

			rows := harness.rows(t, started.ID)
			if len(rows) != 2 || !rows[1].IsError || rows[1].Role != "assistant" || rows[1].ErrorID == 0 {
				t.Fatalf("rows = %+v, want user and an error assistant row", rows)
			}
			recorded := harness.errorsOf(t, "model")
			if len(recorded) != 1 || recorded[0].LinkID != rows[1].ID || recorded[0].Code != "empty_reply" ||
				recorded[0].Message != "The model sent an empty reply" {
				t.Errorf("errors = %+v, want empty_reply linked to %d", recorded, rows[1].ID)
			}
			if calls := len(harness.model.calls()); calls != 1 {
				t.Errorf("model calls = %d, want 1 (turn ends)", calls)
			}
		})
	}
}

func TestErrorRowsLeftOutOfReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{err: errors.New("down")}, step{reply: answer("back")})
		started := harness.start(t, "hi")

		harness.send(t, started.ID, "again")

		if got := roles(harness.model.calls()[1]); !slices.Equal(got, []string{"system", "user", "user"}) {
			t.Errorf("replay roles = %v, want the failed call left out", got)
		}
	})
}

func TestToolErrorResultKeptInReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		badRange := `{"from":"2026-12-08","to":"2026-12-01"}`
		harness := newHarness(
			t,
			step{reply: toolCall("call_1", "get_sleep", badRange)},
			step{reply: answer("oops")},
			step{reply: answer("back")},
		)
		started := harness.start(t, "sleep?")
		rows := harness.rows(t, started.ID)
		tool := rows[2]
		if !tool.IsError {
			t.Fatalf("tool row = %+v, want an error row", tool)
		}

		harness.send(t, started.ID, "again")

		var results []string
		for _, message := range harness.model.calls()[2] {
			if message.Role == "tool" {
				results = append(results, message.Content)
			}
		}
		if !slices.Equal(results, []string{tool.Content}) {
			t.Errorf("replayed tool results = %v, want the saved error result %q", results, tool.Content)
		}
	})
}

func TestToolErrorSavesErrorRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		badRange := `{"from":"2026-12-08","to":"2026-12-01"}`
		harness := newHarness(t, step{reply: toolCall("call_1", "get_sleep", badRange)}, step{reply: answer("oops")})

		started := harness.start(t, "sleep?")

		rows := harness.rows(t, started.ID)
		tool := rows[2]
		if tool.Role != "tool" || !tool.IsError || tool.ErrorID == 0 || !strings.Contains(tool.Content, `"error"`) {
			t.Fatalf("tool row = %+v, want an error row", tool)
		}
		recorded := harness.errorsOf(t, "tool")
		if len(recorded) != 1 || recorded[0].Code != "bad_range" || recorded[0].ToolName != "get_sleep" ||
			recorded[0].LinkID != tool.ID || recorded[0].ID != tool.ErrorID {
			t.Errorf("errors = %+v, want bad_range linked to row %d", recorded, tool.ID)
		}
	})
}

func TestTurnStoreFailureEndsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.model.script = []step{{
			reply: answer("lost"),
			before: func(context.Context) {
				if err := harness.database.Close(); err != nil {
					t.Errorf("close store: %v", err)
				}
			},
		}}

		started, err := harness.service.Start(t.Context(), "hi")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}

		waitNotRunning(t, harness.service, started.ID)
	})
}

// waitNotRunning waits until every goroutine of the bubble is blocked or
// done, then checks chatID's turn ended; for tests whose store is gone.
func waitNotRunning(t *testing.T, service *chats.Service, chatID int64) {
	t.Helper()
	synctest.Wait()
	if service.Running(chatID) {
		t.Fatal("turn still running")
	}
}
