package chats_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
	"github.com/dianabarsan/vibe-training/internal/syncer"
)

func TestPromptHasDateAndTypes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		storeTypes(t, harness.database)

		harness.start(t, "hi")

		// Only the parts the code fills in are checked, so prompt wording can
		// change without touching this test.
		got := harness.model.calls()[0][0]
		if got.Role != "system" {
			t.Errorf("first message role = %q, want system", got.Role)
		}
		for _, want := range []string{
			"Wednesday, 2026-12-09, 07:44 (test)",
			"mobility (1), running (1; 2 incl. children), strength_training (1), trail_running (1)",
			chats.MemoryRules + "\n" + chats.SearchRules,
		} {
			if !strings.Contains(got.Content, want) {
				t.Errorf("system prompt lacks %q:\n%s", want, got.Content)
			}
		}
		if tools := harness.model.toolsOf(0); len(tools) != 11 {
			t.Errorf("tools sent = %d, want 11", len(tools))
		}
	})
}

// TestPromptAsksForCavemanStyle pins the owner's choice that the coach
// answers in caveman style (2026-12-16).
func TestPromptAsksForCavemanStyle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)

		harness.start(t, "hi")

		got := harness.model.calls()[0][0].Content
		want := "Respond terse like smart caveman. All technical substance stay. Only fluff die.\n" +
			"Reader pays per token on small screen. Every word earns its place. Every fact survives.\n"
		if !strings.Contains(got, want) {
			t.Errorf("system prompt lacks the caveman style lines:\n%s", got)
		}
	})
}

func TestPromptDataLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		failed := mustStartSync(t, harness.database)
		done := mustStartSync(t, harness.database)
		harness.sync.set(syncer.Status{State: syncer.StateIdle, LastSyncID: failed, LastSyncDone: false})
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(context.Context) {
					harness.sync.set(
						syncer.Status{State: syncer.StateIdle, LastSyncID: done, LastSyncDone: true},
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

// mustStartSync opens a sync_log row and returns its id.
func mustStartSync(t *testing.T, database *db.DB) int64 {
	t.Helper()
	var id int64
	err := database.SQL().QueryRowContext(
		t.Context(),
		`INSERT INTO sync_log (started_at, trigger) VALUES (?, 'server_start') RETURNING id`,
		db.FormatTime(testNow),
	).Scan(&id)
	if err != nil {
		t.Fatalf("add sync_log row: %v", err)
	}
	return id
}

func TestTurnRowsCarrySyncState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		running := mustStartSync(t, harness.database)
		done := mustStartSync(t, harness.database)
		harness.sync.set(syncer.Status{State: syncer.StateSyncing, LastSyncID: running})
		harness.model.script = []step{
			{
				reply: toolCall("call_1", "get_sleep", sleepRange),
				before: func(context.Context) {
					harness.sync.set(
						syncer.Status{State: syncer.StateIdle, LastSyncID: done, LastSyncDone: true},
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

// storeBlockEntries saves an about-me version and its split entries.
func storeBlockEntries(t *testing.T, database *db.DB, entries ...memories.Memory) {
	t.Helper()
	version, err := memories.AddAboutMe(t.Context(), database, "block text", testNow)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	if _, err := memories.WriteSplit(t.Context(), database, version.ID, entries); err != nil {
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
			harness.database,
			memories.Memory{
				Key:    "injury_ankle",
				Type:   memories.TypeFact,
				Text:   "Left ankle sore since March, no hills",
				Date:   "2026-03-01 00:00:00",
				Approx: true,
			},
			memories.Memory{Key: "goal", Type: memories.TypeFact, Text: "Half marathon on 12 April, under 1:50"},
		)
		addChatEntry(
			t,
			harness.database,
			memories.Memory{Key: "bench_default", Text: "Bench press default 40 kg", Date: "2026-11-02 18:20:11"},
		)
		addChatEntry(t, harness.database, memories.Memory{
			Key:    "easy_target",
			Type:   memories.TypeCoachNote,
			Text:   "Easy pace 6:00/km, app says 6:10",
			Reason: "HR falling at the same pace",
			Date:   "2026-11-20 19:05:42",
		})

		prompt := firstPrompt(t, harness)

		want := chats.SearchRules + `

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
		addChatEntry(t, harness.database, memories.Memory{Key: "shoes", Text: "Prefers 4 mm drop", Reason: "said so"})

		prompt := firstPrompt(t, harness)

		if want := "\nFrom chats:\n- shoes (fact): Prefers 4 mm drop. Reason: said so"; !strings.HasSuffix(prompt, want) {
			t.Errorf("prompt ends\n%s\nwant to end with %q", prompt, want)
		}
	})
}

func TestPromptMemoryEmptyGroupsLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		none := newHarness(t)
		if prompt := firstPrompt(t, none); strings.Contains(prompt, "Memory:") || !strings.HasSuffix(prompt, chats.SearchRules) {
			t.Errorf("no entries: prompt should end with the rules and have no Memory:\n%s", prompt)
		}

		chatOnly := newHarness(t)
		addChatEntry(t, chatOnly.database, memories.Memory{Key: "shoes", Text: "Prefers 4 mm drop"})
		prompt := firstPrompt(t, chatOnly)
		if !strings.Contains(prompt, "\n\nMemory:\nFrom chats:\n- shoes (fact): Prefers 4 mm drop") || strings.Contains(prompt, "About me") && strings.Contains(prompt, "About me (from my block):\n") {
			t.Errorf("chat entries only: prompt =\n%s", prompt)
		}

		blockOnly := newHarness(t)
		storeBlockEntries(t, blockOnly.database, memories.Memory{Key: "goal", Type: memories.TypeFact, Text: "Half marathon"})
		prompt = firstPrompt(t, blockOnly)
		if !strings.HasSuffix(prompt, "\n\nMemory:\nAbout me (from my block):\n- goal: Half marathon") || strings.Contains(prompt, "From chats:") {
			t.Errorf("block entries only: prompt =\n%s", prompt)
		}
	})
}

func TestPromptMemoryRules(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prompt := firstPrompt(t, newHarness(t))

		if !strings.Contains(prompt, chats.MemoryRules+"\n"+chats.SearchRules) {
			t.Errorf("prompt lacks the memory rules followed by the search rules:\n%s", prompt)
		}
	})
}
