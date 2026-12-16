package memories_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// TestQueriesReturnDatabaseErrors checks every query hands back the database's
// own error instead of hiding it or failing some other way.
func TestQueriesReturnDatabaseErrors(t *testing.T) {
	database := openStore(t)
	breakDatabase(t, database)
	ctx := t.Context()
	calls := map[string]func() error{
		"Memories":        func() error { _, err := memories.Memories(ctx, database); return err },
		"EditMemory":      func() error { return memories.EditMemory(ctx, database, 1, memories.MemoryEdit{}, time.Now()) },
		"DeleteMemory":    func() error { return memories.DeleteMemory(ctx, database, 1, time.Now()) },
		"AddAboutMe":      func() error { _, err := memories.AddAboutMe(ctx, database, "x", time.Now()); return err },
		"NewestAboutMe":   func() error { _, err := memories.NewestAboutMe(ctx, database); return err },
		"AboutMeVersions": func() error { _, err := memories.AboutMeVersions(ctx, database); return err },
		"WriteSplit":      func() error { _, err := memories.WriteSplit(ctx, database, 1, nil); return err },
		"FailSplit": func() error {
			_, err := memories.FailSplit(ctx, database, 1, errorlog.Error{At: time.Now(), Type: "split"})
			return err
		},
		"RetrySplit": func() error { return memories.RetrySplit(ctx, database) },
	}
	for name, call := range calls {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}

func TestToolsReportAClosedDatabase(t *testing.T) {
	tools, database := newTools(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for name, arguments := range map[string]string{
		"remember":             factArguments,
		"forget":               `{"key":"bench_default","reason":"x"}`,
		"get_about_me_history": `{}`,
	} {
		if result := tools.Run(t, name, arguments); result.ErrCode != "read_failed" {
			t.Errorf("%s: code = %q, want read_failed", name, result.ErrCode)
		}
	}
}

func TestStartWithModelSplitsSavedText(t *testing.T) {
	database := openStore(t)
	model := &fakeModel{handlers: []func(ctx context.Context) (llmconnector.Reply, error){
		replying(entriesReply(map[string]any{"key": "goal", "text": "Half marathon"}), nil),
	}}
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone}, Now: time.Now}
	feature := memories.Start(env, splitOnlyModel{model}, nil, &fakeWaker{t: t, database: database})
	defer feature.Shutdown()

	rec := (routeFixture{feature: feature, database: database}).call(t, "PUT /api/memory/me", "", `{"text": "Goal: half marathon"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for newest(t, database).SplitStatus == memories.SplitPending {
		if time.Now().After(deadline) {
			t.Fatal("split still pending after 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := newest(t, database).SplitStatus; got != memories.SplitDone {
		t.Errorf("split status = %q, want done", got)
	}
}

func TestPutMemoryBadBody(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Kind: memories.KindFact, Text: "x"}, "")
	if rec := fixture.put(t, id, `{"txt": "x"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// splitOnlyModel is a full llmconnector.Model whose only working call is
// ForceTool, the one the split uses.
type splitOnlyModel struct{ *fakeModel }

func (splitOnlyModel) Chat(context.Context, []llmconnector.Message, []llmconnector.Tool) (llmconnector.Reply, error) {
	return llmconnector.Reply{}, errors.New("not used")
}

func (splitOnlyModel) Embed(context.Context, string, []string) (llmconnector.Embeddings, error) {
	return llmconnector.Embeddings{}, errors.New("not used")
}
