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
- Activity types: use these keys for list_activities' type filter: mobility (1), running (1; 2 incl. children), strength_training (1), trail_running (1).`
		if got := harness.model.calls()[0][0]; got.Role != "system" || got.Content != want {
			t.Errorf("system prompt =\n%s\nwant\n%s", got.Content, want)
		}
		if tools := harness.model.toolsOf(0); len(tools) != 6 {
			t.Errorf("tools sent = %d, want 6", len(tools))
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
					harness.sync.set(garminsync.Status{State: garminsync.StateUpToDate, LastSyncID: done, LastSyncDone: true})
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
					harness.sync.set(garminsync.Status{State: garminsync.StateUpToDate, LastSyncID: done, LastSyncDone: true})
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
