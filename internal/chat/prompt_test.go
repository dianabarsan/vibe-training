package chat_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/store"
)

func TestPromptHasDateAndTypes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		storeAll(t, harness.db)

		harness.start(t, "hi")

		want := `You are a running and strength coach for one person. Answer briefly and plainly.

Today: Wednesday, 2026-12-09, 07:44 (test).
Units: km, min/km, kg.
data: stale

Rules:
- Read every number about my training, sleep and health through the tools. Never guess or invent one.
- Ask the tools for the narrowest date range that answers the question.
- If your own calculation disagrees with a number the app gives, say so plainly: it means a fault somewhere.
- When data is stale or a tool says something is missing, say that the newest data may be missing.
- Activity types: use these keys for list_activities' type filter: mobility (1), running (1; 2 incl. children), strength_training (1), trail_running (1).` + "\n" + memoryRules + "\n" + searchRules
		if got := harness.model.calls()[0][0]; got.Role != "system" || got.Content != want {
			t.Errorf("system prompt =\n%s\nwant\n%s", got.Content, want)
		}
		if tools := harness.model.toolsOf(0); len(tools) != 11 {
			t.Errorf("tools sent = %d, want 11", len(tools))
		}
	})
}

func TestPromptDataLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failed := mustStartSync(t, harness.db)
		done := mustStartSync(t, harness.db)
		harness.sync.set(garminsync.Status{State: garminsync.StateIdle, LastSyncID: failed, LastSyncDone: false})
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(context.Context) {
					harness.sync.set(
						garminsync.Status{State: garminsync.StateUpToDate, LastSyncID: done, LastSyncDone: true},
					)
				},
			},
			{reply: answer("ok")},
		}

		harness.start(t, "hi")

		var lines []string
		for _, call := range harness.model.calls() {
			lines = append(lines, dataLine(call[0].Content))
		}
		if !slices.Equal(lines, []string{"data: stale", "data: fresh"}) {
			t.Errorf("data lines per call = %v, want stale then fresh", lines)
		}
	})
}

// dataLine returns the prompt's "data: ..." line.
func dataLine(prompt string) string {
	for line := range strings.SplitSeq(prompt, "\n") {
		if strings.HasPrefix(line, "data: ") {
			return line
		}
	}
	return ""
}

// mustStartSync opens a syncs row and returns its id.
func mustStartSync(t *testing.T, db *store.Store) int64 {
	t.Helper()
	id, err := db.StartSync(t.Context(), garminsync.TriggerServerStart, testNow)
	if err != nil {
		t.Fatalf("StartSync: %v", err)
	}
	return id
}

func TestTurnRowsCarrySyncState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		running := mustStartSync(t, harness.db)
		done := mustStartSync(t, harness.db)
		harness.sync.set(garminsync.Status{State: garminsync.StateSyncing, LastSyncID: running})
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(context.Context) {
					harness.sync.set(
						garminsync.Status{State: garminsync.StateUpToDate, LastSyncID: done, LastSyncDone: true},
					)
				},
			},
			{reply: answer("ok")},
		}

		started := harness.start(t, "hi")

		type seen struct {
			syncID int64
			fresh  bool
		}
		var got []seen
		for _, row := range harness.rows(t, started.ID) {
			got = append(got, seen{row.SyncID, row.DataFresh})
		}
		want := []seen{{running, false}, {running, false}, {done, true}, {done, true}}
		if !slices.Equal(got, want) {
			t.Errorf("rows' sync state = %v, want %v (the turn never waits for the sync)", got, want)
		}
	})
}

func TestTurnRowsWithoutSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: answer("ok")})

		started := harness.start(t, "hi")

		for _, row := range harness.rows(t, started.ID) {
			if row.SyncID != 0 || row.DataFresh {
				t.Errorf("row = %+v, want no sync and stale", row)
			}
		}
	})
}

// memoryRules are the decision 34 rules, as they end the Rules list.
const memoryRules = `- Save facts about me and your coaching judgments with remember as soon as they come up. Don't ask first.
- A coach note needs a reason: what in my data or my words led to it.
- Keys name the topic, not the judgment (easy_target, not easy_too_fast). Reuse the existing key for the same topic; the new entry replaces the old.
- Never save numbers you calculated or read from tools; read them again when needed.
- Entries "About me (from my block)" are mine. If I say something that changes one, tell me to update my block on the Memory page.
- If a key is under both headings with different values, tell me and ask which is right.
- Use forget when an entry is no longer true, with the reason.`

// searchRules are the decision 17 rules, as they end the Rules list.
const searchRules = `- When I refer to something from before, or you need my history (injuries, past advice, what I said), call search_past before answering. Use get_chat to read around a hit.
- search_past finds my past messages, your past final replies and old memory entries. It does not search Garmin data; use the data tools for numbers.
- A hit's date is when it was said (approx when worked out). Say when something was said if it matters.`

// storeBlockEntries saves an about-me version and its split entries.
func storeBlockEntries(t *testing.T, db *store.Store, entries ...store.Memory) {
	t.Helper()
	version, err := db.AddAboutMe(t.Context(), "block text", testNow)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	if _, err := db.WriteSplit(t.Context(), version.ID, entries); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}
}

// firstPrompt starts a chat and returns the system prompt of its first call.
func firstPrompt(t *testing.T, harness *harness) string {
	t.Helper()
	harness.start(t, "hi")
	return harness.model.calls()[0][0].Content
}

func TestPromptMemorySection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		storeBlockEntries(
			t,
			harness.db,
			store.Memory{
				Key:    "injury_ankle",
				Kind:   store.KindFact,
				Text:   "Left ankle sore since March, no hills",
				Date:   "2026-03-01 00:00:00",
				Approx: true,
			},
			store.Memory{Key: "goal", Kind: store.KindFact, Text: "Half marathon on 12 April, under 1:50"},
		)
		addChatEntry(
			t,
			harness.db,
			store.Memory{Key: "bench_default", Text: "Bench press default 40 kg", Date: "2026-11-02 18:20:11"},
		)
		addChatEntry(t, harness.db, store.Memory{
			Key:    "easy_target",
			Kind:   store.KindCoachNote,
			Text:   "Easy pace 6:00/km, app says 6:10",
			Reason: "HR falling at the same pace",
			Date:   "2026-11-20 19:05:42",
		})

		prompt := firstPrompt(t, harness)

		want := memoryRules + "\n" + searchRules + `

Memory:
About me (from my block):
- goal: Half marathon on 12 April, under 1:50
- injury_ankle: Left ankle sore since March, no hills (since 2026-03-01 00:00:00, approx)
From chats:
- bench_default (fact): Bench press default 40 kg (since 2026-11-02 18:20:11)
- easy_target (coach note): Easy pace 6:00/km, app says 6:10. Reason: HR falling at the same pace (since 2026-11-20 19:05:42)`
		if !strings.HasSuffix(prompt, want) {
			t.Errorf("prompt ends\n%s\nwant to end with\n%s", prompt, want)
		}
	})
}

func TestPromptMemoryFactWithReasonAndNoDate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		addChatEntry(t, harness.db, store.Memory{Key: "shoes", Text: "Prefers 4 mm drop", Reason: "said so"})

		prompt := firstPrompt(t, harness)

		if want := "\nFrom chats:\n- shoes (fact): Prefers 4 mm drop. Reason: said so"; !strings.HasSuffix(prompt, want) {
			t.Errorf("prompt ends\n%s\nwant to end with %q", prompt, want)
		}
	})
}

func TestPromptMemoryEmptyGroupsLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		none := newHarness(t)
		if prompt := firstPrompt(t, none); strings.Contains(prompt, "Memory:") || !strings.HasSuffix(prompt, searchRules) {
			t.Errorf("no entries: prompt should end with the rules and have no Memory:\n%s", prompt)
		}

		chatOnly := newHarness(t)
		addChatEntry(t, chatOnly.db, store.Memory{Key: "shoes", Text: "Prefers 4 mm drop"})
		prompt := firstPrompt(t, chatOnly)
		if !strings.Contains(prompt, "\n\nMemory:\nFrom chats:\n- shoes (fact): Prefers 4 mm drop") || strings.Contains(prompt, "About me") && strings.Contains(prompt, "About me (from my block):\n") {
			t.Errorf("chat entries only: prompt =\n%s", prompt)
		}

		blockOnly := newHarness(t)
		storeBlockEntries(t, blockOnly.db, store.Memory{Key: "goal", Kind: store.KindFact, Text: "Half marathon"})
		prompt = firstPrompt(t, blockOnly)
		if !strings.HasSuffix(prompt, "\n\nMemory:\nAbout me (from my block):\n- goal: Half marathon") || strings.Contains(prompt, "From chats:") {
			t.Errorf("block entries only: prompt =\n%s", prompt)
		}
	})
}

func TestPromptMemoryRules(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prompt := firstPrompt(t, newHarness(t))

		if !strings.Contains(prompt, "type filter: ") || !strings.Contains(prompt, ".\n"+memoryRules+"\n"+searchRules) {
			t.Errorf("prompt lacks the memory rules right after the activity types line:\n%s", prompt)
		}
	})
}
