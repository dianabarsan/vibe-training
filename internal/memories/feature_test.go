package memories_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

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
