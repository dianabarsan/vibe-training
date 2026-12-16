package chats_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/search"
)

// testZone is the owner's zone in these tests: UTC+2, like Bucharest in winter.
var testZone = time.FixedZone("test", 2*60*60)

// testEmbedModel is the embedding model of the fake searcher and the waker.
const testEmbedModel = "embed-model"

// testCutoff is the search cutoff newTools uses.
const testCutoff = 0.35

// fakeSearcher embeds every query as queryVector, or fails with err.
type fakeSearcher struct {
	err error
}

// queryVector is the fake searcher's vector for every query.
var queryVector = []float32{1, 0}

func (searcher *fakeSearcher) EmbedQuery(context.Context, string) ([]float32, error) {
	if searcher.err != nil {
		return nil, searcher.err
	}
	return queryVector, nil
}

func (searcher *fakeSearcher) Model() string { return testEmbedModel }

// newTools opens an empty store and returns tools over it, with a working
// fake searcher and testCutoff.
func newTools(t *testing.T) (*chats.Toolbox, *db.DB) {
	t.Helper()
	return newToolsWith(t, &fakeSearcher{}, testCutoff)
}

// toolList is every registered tool over database at the test clock, the
// way main.go builds them, with search_past searching with searcher and
// cutoff.
func toolList(database *db.DB, searcher search.Searcher, cutoff float64) []llmtools.Tool {
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone}, Now: func() time.Time { return testNow }}
	own := map[string]llmtools.Tool{}
	for _, tool := range search.NewTools(database, searcher, cutoff) {
		own[tool.Spec.Name] = tool
	}
	all := llmtools.Build(env, nil, nil)
	for index, tool := range all {
		if replacement, ok := own[tool.Spec.Name]; ok {
			all[index] = replacement
		}
	}
	return all
}

// newToolsWith opens an empty store and returns every tool over it, with
// search_past searching with searcher and cutoff.
func newToolsWith(t *testing.T, searcher search.Searcher, cutoff float64) (*chats.Toolbox, *db.DB) {
	t.Helper()
	database := openStore(t)
	return chats.NewToolbox(toolList(database, searcher, cutoff)), database
}

// addActivity stores an activity with the given ids, type, start and raw JSON.
func addActivity(t *testing.T, database *db.DB, activity garminsync.Activity, raw string) {
	t.Helper()
	activity.Day = activity.StartLocal.Format(time.DateOnly)
	activity.Raw = json.RawMessage(raw)
	if _, err := garminsync.UpsertActivity(t.Context(), database, activity); err != nil {
		t.Fatalf("UpsertActivity %d: %v", activity.ID, err)
	}
}

// at is a local time in testZone.
func at(day, clock string) time.Time {
	moment, err := time.ParseInLocation(time.DateTime, day+" "+clock, testZone)
	if err != nil {
		panic(err)
	}
	return moment
}

// runFailing runs a tool that must fail with code and checks the error body.
func runFailing(t *testing.T, tools *chats.Toolbox, name, arguments, code string) {
	t.Helper()
	result := tools.Run(t.Context(), 0, name, arguments)
	if result.ErrCode != code {
		t.Fatalf("%s(%s) code = %q, want %q (content %s)", name, arguments, result.ErrCode, code, result.Content)
	}
	body := decode(t, result.Content)
	if body["error"] != result.ErrMessage || result.ErrMessage == "" {
		t.Errorf("error body = %v, message %q; want the message as error", body, result.ErrMessage)
	}
}

func decode(t *testing.T, content string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, content)
	}
	return body
}

// items returns the list under key in a decoded result.
func items(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := body[key].([]any)
	if !ok {
		t.Fatalf("result has no list %q: %v", key, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// object returns the object under key in a decoded result.
func object(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	found, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("result has no object %q: %v", key, body)
	}
	return found
}

// wantValues checks the listed values in item, compared as JSON.
func wantValues(t *testing.T, item map[string]any, want map[string]any) {
	t.Helper()
	for key, value := range want {
		got, _ := json.Marshal(item[key])
		expected, _ := json.Marshal(value)
		if string(got) != string(expected) {
			t.Errorf("%s = %s, want %s", key, got, expected)
		}
	}
}

// storeTypes stores a run (101), a trail run under it (102), a strength
// session (201) and a mobility session (301), for the prompt's type list.
func storeTypes(t *testing.T, database *db.DB) {
	t.Helper()
	for _, activity := range []garminsync.Activity{
		{ID: 101, StartLocal: at("2026-12-03", "09:00:00"), TypeKey: "running", TypeID: 1, ParentTypeID: 17},
		{ID: 102, StartLocal: at("2026-12-03", "18:00:00"), TypeKey: "trail_running", TypeID: 6, ParentTypeID: 1},
		{ID: 201, StartLocal: at("2026-12-04", "18:00:00"), TypeKey: "strength_training", TypeID: 13, ParentTypeID: 29},
		{ID: 301, StartLocal: at("2026-12-05", "07:30:00"), TypeKey: "mobility", TypeID: 266, ParentTypeID: 29},
	} {
		addActivity(t, database, activity, `{}`)
	}
}

// openStore opens an empty database in testZone and closes it after the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return database
}

// listErrors returns the newest error rows of errorType.
func listErrors(t *testing.T, database *db.DB, errorType string, limit int) []errorlog.Error {
	t.Helper()
	got, err := errorlog.Recent(t.Context(), database.SQL(), errorType, limit)
	if err != nil {
		t.Fatalf("errorlog.Recent(%q, %d): %v", errorType, limit, err)
	}
	return got
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) {
	t.Helper()
	if spec.Description != description {
		t.Errorf("%s description = %q\nwant %q", spec.Name, spec.Description, description)
	}
	var got, want bytes.Buffer
	if err := json.Compact(&got, spec.Parameters); err != nil {
		t.Fatalf("%s parameters are not JSON: %v", spec.Name, err)
	}
	if err := json.Compact(&want, []byte(parameters)); err != nil {
		t.Fatalf("want parameters are not JSON: %v", err)
	}
	if got.String() != want.String() {
		t.Errorf("%s parameters = %s\nwant %s", spec.Name, got.String(), want.String())
	}
}
