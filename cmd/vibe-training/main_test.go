package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// TestStartFeaturesServesEveryRoute checks that every feature is in the list
// main hands to the server: a feature left out would answer the /api/
// catch-all's 404, and no feature's own test would notice.
func TestStartFeaturesServesEveryRoute(t *testing.T) {
	cfg := config.Config{Location: time.UTC, EmbeddingModel: "test-embedding"}
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "app.db"), cfg.Location)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	features, shutdown := startFeatures(cfg, database)
	defer shutdown()

	var got []string
	for _, feature := range features {
		for pattern := range feature.Routes() {
			got = append(got, pattern)
		}
	}
	slices.Sort(got)
	want := []string{
		"DELETE /api/memory/{id}",
		"GET /api/chats",
		"GET /api/chats/status",
		"GET /api/chats/{id}",
		"GET /api/chats/{id}/stream",
		"GET /api/data/activities",
		"GET /api/data/activities/{id}/splits",
		"GET /api/data/activity-count",
		"GET /api/data/health-count",
		"GET /api/data/sync-status",
		"GET /api/history/status",
		"GET /api/memory",
		"GET /api/memory/me/versions",
		"POST /api/chats",
		"POST /api/chats/{id}/messages",
		"POST /api/data/activities/{id}/refresh",
		"POST /api/data/fetch-history",
		"POST /api/data/sync",
		"POST /api/data/sync/stop",
		"POST /api/memory/me/split",
		"PUT /api/memory/me",
		"PUT /api/memory/{id}",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v\nwant %v", got, want)
	}
}

// TestMainBuildsEveryTool checks that main links every feature that
// registers tools: a feature package nothing imports never runs its init,
// and its tools silently vanish from the model's list.
func TestMainBuildsEveryTool(t *testing.T) {
	env := llmtools.Env{Config: config.Config{Location: time.UTC}, Now: time.Now}
	var got []string
	for _, tool := range llmtools.Build(env, nil, nil) {
		got = append(got, tool.Spec.Name)
	}
	slices.Sort(got)
	want := []string{
		"forget",
		"get_about_me_history",
		"get_activity",
		"get_chat",
		"get_daily",
		"get_hrv",
		"get_sleep",
		"get_vo2max",
		"list_activities",
		"remember",
		"search_past",
	}
	if !slices.Equal(got, want) {
		t.Errorf("tools = %v\nwant %v", got, want)
	}
}
