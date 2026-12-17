package memories_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// fakeWaker records, at each Wake, how many memory_archive pieces were
// pending then.
type fakeWaker struct {
	t        *testing.T
	database *db.DB
	history  []int
}

func (waker *fakeWaker) Wake() {
	pieces, err := history.GetPendingPieces(waker.t.Context(), waker.database, "embed-model", 100)
	if err != nil {
		waker.t.Errorf("GetPendingPieces: %v", err)
	}
	count := 0
	for _, piece := range pieces {
		if piece.Type == history.TypeMemoryArchive {
			count++
		}
	}
	waker.history = append(waker.history, count)
}

// routeFixture is the memory feature over a fresh database, without a model,
// so saved versions stay pending.
type routeFixture struct {
	feature  *memories.Feature
	database *db.DB
	waker    *fakeWaker
}

func newRouteFixture(t *testing.T, location *time.Location) routeFixture {
	t.Helper()
	database := openStore(t)
	waker := &fakeWaker{t: t, database: database}
	env := llmtools.Env{DB: database, Config: config.Config{Location: location}, Now: time.Now}
	feature := memories.Start(env, nil, nil, waker)
	t.Cleanup(feature.Shutdown)
	return routeFixture{feature: feature, database: database, waker: waker}
}

// call runs the handler of route ("METHOD /path" as in Routes) for a request
// to path with body; an empty path is the route's own.
func (fixture routeFixture) call(t *testing.T, route, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler, ok := fixture.feature.Routes()[route]
	if !ok {
		t.Fatalf("no route %q", route)
	}
	method, pattern, _ := strings.Cut(route, " ")
	if path == "" {
		path = pattern
	}
	mux := http.NewServeMux()
	mux.HandleFunc(route, handler) // fills request.PathValue
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder
}

// put sends body to PUT /api/memory/{id}.
func (fixture routeFixture) put(t *testing.T, id int64, body string) *httptest.ResponseRecorder {
	t.Helper()
	return fixture.call(t, "PUT /api/memory/{id}", "/api/memory/"+strconv.FormatInt(id, 10), body)
}

// addChatEntry stores a chat entry through a remember row and returns its id.
func (fixture routeFixture) addChatEntry(t *testing.T, entry memories.Memory, reason string) int64 {
	t.Helper()
	conversation, _ := mustCreateChat(t, fixture.database)
	message := remember(t, fixture.database, conversation.ID, entry, reason)
	for _, stored := range fixture.entries(t) {
		if stored.MessageID == message.ID {
			return stored.ID
		}
	}
	t.Fatalf("entry %s not stored", entry.Key)
	return 0
}

// addVersion stores an about-me version created at.
func (fixture routeFixture) addVersion(t *testing.T, text string, at time.Time) memories.AboutMe {
	t.Helper()
	version, err := memories.AddAboutMe(t.Context(), fixture.database, text, at)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	return version
}

func (fixture routeFixture) entries(t *testing.T) []memories.Memory {
	t.Helper()
	entries, err := memories.GetMemories(t.Context(), fixture.database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	return entries
}

func (fixture routeFixture) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := fixture.database.SQL().ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// assertJSONEqual compares two JSON texts by value.
func assertJSONEqual(t *testing.T, got, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		t.Fatalf("got %q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

func errorOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", recorder.Body, err)
	}
	return body["error"]
}

func TestMemoryRoutes(t *testing.T) {
	got := slices.Sorted(maps.Keys(newRouteFixture(t, time.UTC).feature.Routes()))
	want := []string{
		"DELETE /api/memory/{id}",
		"GET /api/memory",
		"GET /api/memory/me/versions",
		"POST /api/memory/me/split",
		"PUT /api/memory/me",
		"PUT /api/memory/{id}",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

func TestGetMemory(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	version := fixture.addVersion(t, "Goal: half marathon", time.Date(2026, 12, 9, 10, 14, 3, 0, time.UTC))
	mustWriteSplit(t, fixture.database, version.ID, memories.Memory{Key: "goal", Text: "Half marathon", Date: "2026-04-12 00:00:00"})
	note := fixture.addChatEntry(t, memories.Memory{
		Key: "easy_target", Type: memories.TypeCoachNote, Text: "Easy pace 6:00/km", Reason: "HR falling", Date: "2026-11-20 19:05:42",
	}, "")
	knee := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "Left knee"}, "")
	var block int64
	for _, entry := range fixture.entries(t) {
		if entry.Source == memories.SourceBlock {
			block = entry.ID
		}
	}

	rec := fixture.call(t, "GET /api/memory", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	want := `{
  "about_me": {
    "id": ` + strconv.FormatInt(version.ID, 10) + `,
    "text": "Goal: half marathon",
    "created_at": "2026-12-09 10:14:03",
    "split_status": "done",
    "split_error": "",
    "entries": [
      {"id": ` + strconv.FormatInt(block, 10) + `, "key": "goal", "text": "Half marathon", "date": "2026-04-12 00:00:00", "approx": false}
    ]
  },
  "chat_entries": [
    {
      "id": ` + strconv.FormatInt(note, 10) + `, "key": "easy_target", "type": "coach_note", "text": "Easy pace 6:00/km",
      "reason": "HR falling", "date": "2026-11-20 19:05:42", "approx": false
    },
    {
      "id": ` + strconv.FormatInt(knee, 10) + `, "key": "knee", "type": "fact", "text": "Left knee",
      "reason": "", "date": null, "approx": false
    }
  ]
}`
	assertJSONEqual(t, rec.Body.String(), want)
}

func TestGetMemoryBeforeSave(t *testing.T) {
	rec := newRouteFixture(t, time.UTC).call(t, "GET /api/memory", "", "")
	assertJSONEqual(t, rec.Body.String(), `{"about_me": null, "chat_entries": []}`)
}

func TestGetMemoryTimesInLocation(t *testing.T) {
	fixture := newRouteFixture(t, time.FixedZone("test", 2*60*60))
	version := fixture.addVersion(t, "x", time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	if _, err := memories.FailSplit(t.Context(), fixture.database, version.ID, errorlog.Error{At: time.Now(), Type: "split", Code: "bad", Message: "bad"}); err != nil {
		t.Fatalf("FailSplit: %v", err)
	}

	body := fixture.call(t, "GET /api/memory", "", "").Body.String()

	if !strings.Contains(body, `"created_at":"2026-12-09 12:00:00"`) {
		t.Errorf("body = %s, want local created_at", body)
	}
	if !strings.Contains(body, `"split_status":"failed"`) {
		t.Errorf("body = %s, want the failed split", body)
	}
}

func TestGetVersionsNewestFirst(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	first := fixture.addVersion(t, "first", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC))
	second := fixture.addVersion(t, "", time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC))

	rec := fixture.call(t, "GET /api/memory/me/versions", "", "")

	assertJSONEqual(t, rec.Body.String(), `{"versions": [
    {"id": `+strconv.FormatInt(second.ID, 10)+`, "text": "", "created_at": "2026-12-02 08:00:00"},
    {"id": `+strconv.FormatInt(first.ID, 10)+`, "text": "first", "created_at": "2026-12-01 08:00:00"}
  ]}`)
}

func TestPutAboutMe(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)

	rec := fixture.call(t, "PUT /api/memory/me", "", `{"text": "  my block \n"}`)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if got := newest(t, fixture.database); got.Text != "my block" || got.SplitStatus != memories.SplitPending {
		t.Errorf("saved %+v, want trimmed and pending", got)
	}
}

func TestPutAboutMeTooLarge(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)

	rec := fixture.call(t, "PUT /api/memory/me", "", `{"text": "`+strings.Repeat("a", 17<<10)+`"}`)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if versions, err := memories.GetAboutMeVersions(t.Context(), fixture.database); err != nil || len(versions) != 0 {
		t.Errorf("versions = %v, %v; want none", versions, err)
	}
}

func TestPutAboutMeBadBody(t *testing.T) {
	rec := newRouteFixture(t, time.UTC).call(t, "PUT /api/memory/me", "", `{"txt": "x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSplitAgain(t *testing.T) {
	t.Run("failed", func(t *testing.T) {
		fixture := newRouteFixture(t, time.UTC)
		version := fixture.addVersion(t, "x", time.Now())
		if _, err := memories.FailSplit(t.Context(), fixture.database, version.ID, errorlog.Error{At: time.Now(), Type: "split", Code: "bad", Message: "bad"}); err != nil {
			t.Fatalf("FailSplit: %v", err)
		}

		rec := fixture.call(t, "POST /api/memory/me/split", "", "")

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if got := newest(t, fixture.database); got.SplitStatus != memories.SplitPending {
			t.Errorf("status = %q, want pending", got.SplitStatus)
		}
	})
	t.Run("not failed", func(t *testing.T) {
		fixture := newRouteFixture(t, time.UTC)
		fixture.addVersion(t, "x", time.Now())

		if rec := fixture.call(t, "POST /api/memory/me/split", "", ""); rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", rec.Code)
		}
	})
}

func TestPutMemory(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "easy_target", Type: memories.TypeCoachNote, Text: "old"}, "why")
	body := `{
  "text": "Easy pace 6:00/km",
  "reason": "HR falling",
  "date": "2026-11-20",
  "approx": true,
  "archive_reason": "typo"
}`

	rec := fixture.put(t, id, body)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	got := fixture.entries(t)[0]
	if got.Text != "Easy pace 6:00/km" || got.Reason != "HR falling" || got.Date != "2026-11-20 00:00:00" || !got.Approx {
		t.Errorf("entry = %+v", got)
	}
	var archiveReason string
	err := fixture.database.SQL().QueryRowContext(t.Context(), "SELECT archive_reason FROM memory_archive").Scan(&archiveReason)
	if err != nil || archiveReason != "typo" {
		t.Errorf("archive_reason = %q, %v; want typo", archiveReason, err)
	}
}

func TestPutMemoryBadEntry(t *testing.T) {
	_, emptyErr := memories.CheckEntry("easy_target", "", "", false)
	_, approxErr := memories.CheckEntry("easy_target", "x", "", true)
	tests := []struct {
		name, memoryType, body, message string
	}{
		{"empty text", memories.TypeFact, `{"text": ""}`, emptyErr.Error()},
		{"approx without date", memories.TypeFact, `{"text": "x", "approx": true}`, approxErr.Error()},
		{"coach note without reason", memories.TypeCoachNote, `{"text": "x"}`, "a coach_note needs a reason"},
		{"coach note blank reason", memories.TypeCoachNote, `{"text": "x", "reason": "  "}`, "a coach_note needs a reason"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRouteFixture(t, time.UTC)
			id := fixture.addChatEntry(t, memories.Memory{Key: "easy_target", Type: test.memoryType, Text: "old"}, "why")

			rec := fixture.put(t, id, test.body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if got := errorOf(t, rec); got != test.message {
				t.Errorf("error = %q, want %q", got, test.message)
			}
			if got := fixture.entries(t)[0].Text; got != "old" {
				t.Errorf("edited to %q despite the failed check", got)
			}
		})
	}
}

func TestPutMemoryBlockEntryOrUnknownID(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	version := fixture.addVersion(t, "x", time.Now())
	mustWriteSplit(t, fixture.database, version.ID, memories.Memory{Key: "goal", Text: "x"})
	block := fixture.entries(t)[0].ID

	for _, id := range []int64{block, block + 100} {
		if rec := fixture.put(t, id, `{"text": "new"}`); rec.Code != http.StatusNotFound {
			t.Errorf("id %d: status = %d, want 404", id, rec.Code)
		}
	}
	if got := fixture.entries(t)[0].Text; got != "x" {
		t.Errorf("block entry edited to %q", got)
	}
}

func TestPutMemoryBadID(t *testing.T) {
	rec := newRouteFixture(t, time.UTC).call(t, "PUT /api/memory/{id}", "/api/memory/abc", `{"text": "x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDeleteMemory(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "x"}, "")
	version := fixture.addVersion(t, "x", time.Now())
	mustWriteSplit(t, fixture.database, version.ID, memories.Memory{Key: "goal", Text: "x"})

	rec := fixture.call(t, "DELETE /api/memory/{id}", "/api/memory/"+strconv.FormatInt(id, 10), "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	remaining := fixture.entries(t)
	if len(remaining) != 1 || remaining[0].Source != memories.SourceBlock {
		t.Fatalf("entries = %+v, want only the block entry", remaining)
	}

	rec = fixture.call(t, "DELETE /api/memory/{id}", "/api/memory/"+strconv.FormatInt(remaining[0].ID, 10), "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a block entry", rec.Code)
	}
}

func TestDeleteMemoryBadID(t *testing.T) {
	rec := newRouteFixture(t, time.UTC).call(t, "DELETE /api/memory/{id}", "/api/memory/abc", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestMemoryServerErrors(t *testing.T) {
	failing := func(query string) func(t *testing.T, fixture routeFixture) {
		return func(t *testing.T, fixture routeFixture) { fixture.exec(t, query) }
	}
	closed := func(t *testing.T, fixture routeFixture) {
		if err := fixture.database.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	tests := []struct {
		name        string
		breakIt     func(t *testing.T, fixture routeFixture)
		route, body string
	}{
		{"about me read", closed, "GET /api/memory", ""},
		{"memories read", failing("DROP TABLE memories"), "GET /api/memory", ""},
		{"versions read", closed, "GET /api/memory/me/versions", ""},
		{"save", closed, "PUT /api/memory/me", `{"text": "x"}`},
		{"split again", closed, "POST /api/memory/me/split", ""},
		{"edit read", closed, "PUT /api/memory/{id}", `{"text": "x"}`},
		{
			"edit",
			failing("CREATE TRIGGER fail BEFORE UPDATE ON memories BEGIN SELECT RAISE(ABORT, 'injected'); END"),
			"PUT /api/memory/{id}", `{"text": "x"}`,
		},
		{"delete", closed, "DELETE /api/memory/{id}", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRouteFixture(t, time.UTC)
			id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "x"}, "")
			test.breakIt(t, fixture)
			path := strings.Replace(strings.SplitN(test.route, " ", 2)[1], "{id}", strconv.FormatInt(id, 10), 1)

			rec := fixture.call(t, test.route, path, test.body)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body)
			}
			if got := errorOf(t, rec); got != "internal error" {
				t.Errorf("error = %q, want no details", got)
			}
		})
	}
}

// TestMemoryEditWakes checks an edit and a delete wake the embedder once
// their memory_archive piece is stored, and a failed one does not (Review
// Focus 5).
func TestMemoryEditWakes(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "old"}, "")
	path := "/api/memory/" + strconv.FormatInt(id, 10)

	edit := fixture.call(t, "PUT /api/memory/{id}", path, `{"text": "new"}`)
	unknown := fixture.call(t, "DELETE /api/memory/{id}", "/api/memory/9999", "")
	deleted := fixture.call(t, "DELETE /api/memory/{id}", path, "")

	if edit.Code != http.StatusNoContent || unknown.Code != http.StatusNotFound || deleted.Code != http.StatusNoContent {
		t.Fatalf("statuses = %d, %d, %d; want 204, 404, 204", edit.Code, unknown.Code, deleted.Code)
	}
	if !reflect.DeepEqual(fixture.waker.history, []int{1, 2}) {
		t.Errorf("pending memory_archive pieces at each wake = %v, want 1, 2", fixture.waker.history)
	}
}

func TestPutMemoryJoinsLineBreaks(t *testing.T) {
	for _, text := range []string{`a\nb`, `a\r\nb`, `  a b\n`} {
		fixture := newRouteFixture(t, time.UTC)
		id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "old"}, "")

		rec := fixture.put(t, id, `{"text": "`+text+`"}`)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
		}
		if got := fixture.entries(t)[0].Text; got != "a b" {
			t.Errorf("text = %q, want %q", got, "a b")
		}
	}
}

func TestPutMemoryReasonRules(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "easy_target", Type: memories.TypeCoachNote, Text: "old"}, "why")

	rec := fixture.put(t, id, `{"text": "x", "reason": "a\nb"}`)
	if got := fixture.entries(t)[0].Reason; rec.Code != http.StatusNoContent || got != "a b" {
		t.Fatalf("status = %d reason = %q, want 204 and %q", rec.Code, got, "a b")
	}

	rec = fixture.put(t, id, `{"text": "x", "reason": "`+strings.Repeat("ă", 300)+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("300 characters: status = %d, want 204: %s", rec.Code, rec.Body)
	}

	rec = fixture.put(t, id, `{"text": "y", "reason": "`+strings.Repeat("a", 301)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("301 characters: status = %d, want 400", rec.Code)
	}
	if got := errorOf(t, rec); got != "reason is 301 characters, over 300" {
		t.Errorf("error = %q, want the reason message", got)
	}
	if got := fixture.entries(t)[0].Text; got != "x" {
		t.Errorf("text = %q: edited despite the failed check", got)
	}
}

func TestPutMemoryBadBody(t *testing.T) {
	fixture := newRouteFixture(t, time.UTC)
	id := fixture.addChatEntry(t, memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "x"}, "")
	if rec := fixture.put(t, id, `{"txt": "x"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}
