package chat_test

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// testZone is the owner's zone in these tests: UTC+2, like Bucharest in winter.
var testZone = time.FixedZone("test", 2*60*60)

// ownerValues are the person-name values in the fixtures; none may reach the model.
var ownerValues = []string{"Ana Runner", "ana_runner", "profile.png"}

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
func newTools(t *testing.T) (*chat.Toolbox, *db.DB) {
	t.Helper()
	return newToolsWith(t, &fakeSearcher{}, testCutoff)
}

// newToolsWith opens an empty store and returns tools over it that search
// with searcher and cutoff.
// toolList is chat's tools over database at the test clock.
func toolList(database *db.DB, searcher chat.Searcher, cutoff float64) []llmtools.Tool {
	return chat.NewTools(
		database,
		testZone,
		func() time.Time { return testNow },
		searcher,
		cutoff,
	).List()
}

func newToolsWith(t *testing.T, searcher chat.Searcher, cutoff float64) (*chat.Toolbox, *db.DB) {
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
	return chat.NewToolbox(toolList(database, searcher, cutoff)), database
}

// addActivity stores an activity with the given ids, type, start and raw JSON.
func addActivity(t *testing.T, database *db.DB, activity db.Activity, raw string) {
	t.Helper()
	activity.Day = activity.StartLocal.Format(time.DateOnly)
	activity.Raw = json.RawMessage(raw)
	if _, err := database.UpsertActivity(t.Context(), activity); err != nil {
		t.Fatalf("UpsertActivity %d: %v", activity.ID, err)
	}
}

// addHealth stores one health day of kind.
func addHealth(t *testing.T, database *db.DB, kind, day, raw string) {
	t.Helper()
	if err := database.UpsertHealthDay(t.Context(), kind, day, json.RawMessage(raw)); err != nil {
		t.Fatalf("UpsertHealthDay %s %s: %v", kind, day, err)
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

// runTool runs a tool that must succeed and decodes its result.
func runTool(t *testing.T, tools *chat.Toolbox, name, arguments string) map[string]any {
	t.Helper()
	result := tools.Run(t.Context(), 0, name, arguments)
	if result.ErrCode != "" {
		t.Fatalf("%s(%s): %s: %s", name, arguments, result.ErrCode, result.ErrMessage)
	}
	return decode(t, result.Content)
}

// runFailing runs a tool that must fail with code and checks the error body.
func runFailing(t *testing.T, tools *chat.Toolbox, name, arguments, code string) {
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

// wantKeys checks that item has exactly the keys in want.
func wantKeys(t *testing.T, item map[string]any, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(item))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("keys = %v\nwant %v", got, want)
	}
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

// wantNoPrivateData checks that content holds no owner name and no GPS.
func wantNoPrivateData(t *testing.T, content string) {
	t.Helper()
	lower := strings.ToLower(content)
	for _, banned := range append(slices.Clone(ownerValues), "owner", "latitude", "longitude", gpsLatitude, gpsLongitude) {
		if strings.Contains(lower, strings.ToLower(banned)) {
			t.Errorf("result contains %q:\n%s", banned, content)
		}
	}
}
