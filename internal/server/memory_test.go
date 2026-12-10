package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/memory"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
)

// fakeMemory is a scripted MemoryService. Zero value: nothing saved.
type fakeMemory struct {
	newest      store.AboutMe
	newestErr   error
	versions    []store.AboutMe
	memories    []store.Memory
	saveErr     error
	readErr     error
	versionsErr error
	memoriesErr error
	splitErr    error
	editErr     error
	deleteErr   error
	gotSaved    string
	gotEditID   int64
	gotEdit     store.MemoryEdit
	gotDeleteID int64
	edits       int
	deletes     int
}

func (fake *fakeMemory) NewestAboutMe(context.Context) (store.AboutMe, error) {
	if fake.readErr != nil {
		return store.AboutMe{}, fake.readErr
	}
	if fake.newestErr != nil {
		return store.AboutMe{}, fake.newestErr
	}
	if fake.newest.ID == 0 {
		return store.AboutMe{}, store.ErrNotFound
	}
	return fake.newest, nil
}

func (fake *fakeMemory) AboutMeVersions(context.Context) ([]store.AboutMe, error) {
	return fake.versions, fake.versionsErr
}

func (fake *fakeMemory) Memories(context.Context) ([]store.Memory, error) {
	return fake.memories, fake.memoriesErr
}

func (fake *fakeMemory) Save(_ context.Context, text string) error {
	fake.gotSaved = text
	return fake.saveErr
}

func (fake *fakeMemory) SplitAgain(context.Context) error { return fake.splitErr }

func (fake *fakeMemory) EditMemory(_ context.Context, id int64, edit store.MemoryEdit) error {
	fake.edits++
	fake.gotEditID, fake.gotEdit = id, edit
	return fake.editErr
}

func (fake *fakeMemory) DeleteMemory(_ context.Context, id int64) error {
	fake.deletes++
	fake.gotDeleteID = id
	return fake.deleteErr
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

func memoryHandler(t *testing.T, fake *fakeMemory) (http.Handler, *http.Cookie) {
	t.Helper()
	handler := server.New(testConfig(t), testFiles(), &fakeData{}, &fakeChat{}, fake, &fakeSearch{})
	return handler, loggedInCookie(t, handler)
}

func send(handler http.Handler, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	return do(handler, dataRequestWithBody(method, path, cookie, body))
}

// chatEntry is a stored chat entry the edit and delete tests work on.
func chatEntry(kind string) store.Memory {
	return store.Memory{ID: 7, Key: "easy_target", Kind: kind, Source: store.SourceChat, Text: "old"}
}

func TestGetMemory(t *testing.T) {
	fake := &fakeMemory{
		newest: store.AboutMe{
			ID:          5,
			Text:        "Goal: half marathon",
			CreatedAt:   time.Date(2026, 12, 9, 10, 14, 3, 0, time.UTC),
			SplitStatus: store.SplitDone,
		},
		memories: []store.Memory{
			{ID: 11, Key: "goal", Kind: store.KindFact, Source: store.SourceBlock, Text: "Half marathon", Date: "2026-04-12 00:00:00"},
			{
				ID: 7, Key: "easy_target", Kind: store.KindCoachNote, Source: store.SourceChat,
				Text: "Easy pace 6:00/km", Reason: "HR falling", Date: "2026-11-20 19:05:42",
			},
			{ID: 8, Key: "knee", Kind: store.KindFact, Source: store.SourceChat, Text: "Left knee", Approx: false},
		},
	}
	handler, cookie := memoryHandler(t, fake)

	rec := do(handler, dataRequest(http.MethodGet, "/api/memory", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	want := `{
  "about_me": {
    "id": 5,
    "text": "Goal: half marathon",
    "created_at": "2026-12-09 10:14:03",
    "split_status": "done",
    "split_error": "",
    "entries": [
      {
        "id": 11,
        "key": "goal",
        "text": "Half marathon",
        "date": "2026-04-12 00:00:00",
        "approx": false
      }
    ]
  },
  "chat_entries": [
    {
      "id": 7,
      "key": "easy_target",
      "kind": "coach_note",
      "text": "Easy pace 6:00/km",
      "reason": "HR falling",
      "date": "2026-11-20 19:05:42",
      "approx": false
    },
    {
      "id": 8,
      "key": "knee",
      "kind": "fact",
      "text": "Left knee",
      "reason": "",
      "date": null,
      "approx": false
    }
  ]
}`
	assertJSONEqual(t, rec.Body.String(), want)
}

func TestGetMemoryBeforeSave(t *testing.T) {
	handler, cookie := memoryHandler(t, &fakeMemory{})

	rec := do(handler, dataRequest(http.MethodGet, "/api/memory", cookie))

	assertJSONEqual(t, rec.Body.String(), `{"about_me": null, "chat_entries": []}`)
}

func TestGetMemoryTimesInLocation(t *testing.T) {
	zone := time.FixedZone("test", 2*60*60)
	cfg := testConfig(t)
	cfg.Location = zone
	fake := &fakeMemory{newest: store.AboutMe{
		ID:          1,
		CreatedAt:   time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		SplitStatus: store.SplitFailed,
		SplitError:  "bad",
	}}
	handler := server.New(cfg, testFiles(), &fakeData{}, &fakeChat{}, fake, &fakeSearch{})

	rec := do(handler, dataRequest(http.MethodGet, "/api/memory", loggedInCookie(t, handler)))

	if !strings.Contains(rec.Body.String(), `"created_at":"2026-12-09 12:00:00"`) {
		t.Fatalf("body = %s, want local created_at", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"split_error":"bad"`) {
		t.Fatalf("body = %s, want split_error", rec.Body)
	}
}

func TestGetVersionsNewestFirst(t *testing.T) {
	fake := &fakeMemory{versions: []store.AboutMe{
		{ID: 1, Text: "first", CreatedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		{ID: 2, Text: "", CreatedAt: time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)},
	}}
	handler, cookie := memoryHandler(t, fake)

	rec := do(handler, dataRequest(http.MethodGet, "/api/memory/me/versions", cookie))

	assertJSONEqual(t, rec.Body.String(), `{
  "versions": [
    {
      "id": 2,
      "text": "",
      "created_at": "2026-12-02 08:00:00"
    },
    {
      "id": 1,
      "text": "first",
      "created_at": "2026-12-01 08:00:00"
    }
  ]
}`)
}

func TestPutAboutMe(t *testing.T) {
	fake := &fakeMemory{}
	handler, cookie := memoryHandler(t, fake)

	rec := send(handler, cookie, http.MethodPut, "/api/memory/me", `{"text": "  my block \n"}`)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if fake.gotSaved != "my block" {
		t.Fatalf("saved = %q, want trimmed", fake.gotSaved)
	}
}

func TestPutAboutMeTooLarge(t *testing.T) {
	fake := &fakeMemory{}
	handler, cookie := memoryHandler(t, fake)
	body := `{"text": "` + strings.Repeat("a", 17<<10) + `"}`

	rec := send(handler, cookie, http.MethodPut, "/api/memory/me", body)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if fake.gotSaved != "" {
		t.Fatalf("saved %q, want nothing", fake.gotSaved)
	}
}

func TestPutAboutMeBadBody(t *testing.T) {
	handler, cookie := memoryHandler(t, &fakeMemory{})

	rec := send(handler, cookie, http.MethodPut, "/api/memory/me", `{"txt": "x"}`)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSplitAgain(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"failed", nil, http.StatusNoContent},
		{"not failed", store.ErrNotFailed, http.StatusConflict},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, cookie := memoryHandler(t, &fakeMemory{splitErr: test.err})

			rec := send(handler, cookie, http.MethodPost, "/api/memory/me/split", "")

			if rec.Code != test.want {
				t.Fatalf("status = %d, want %d", rec.Code, test.want)
			}
		})
	}
}

func TestPutMemory(t *testing.T) {
	fake := &fakeMemory{memories: []store.Memory{chatEntry(store.KindCoachNote)}}
	handler, cookie := memoryHandler(t, fake)
	body := `{
  "text": "Easy pace 6:00/km",
  "reason": "HR falling",
  "date": "2026-11-20",
  "approx": true,
  "archive_reason": "typo"
}`

	rec := send(handler, cookie, http.MethodPut, "/api/memory/7", body)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	want := store.MemoryEdit{
		Text:          "Easy pace 6:00/km",
		Reason:        "HR falling",
		Date:          "2026-11-20 00:00:00",
		ArchiveReason: "typo",
		Approx:        true,
	}
	if fake.gotEditID != 7 || fake.gotEdit != want {
		t.Fatalf("edit = %d %+v, want 7 %+v", fake.gotEditID, fake.gotEdit, want)
	}
}

func TestPutMemoryBadEntry(t *testing.T) {
	_, emptyErr := memory.CheckEntry("easy_target", "", "", false)
	_, approxErr := memory.CheckEntry("easy_target", "x", "", true)
	tests := []struct {
		name    string
		kind    string
		body    string
		message string
	}{
		{"empty text", store.KindFact, `{"text": ""}`, emptyErr.Error()},
		{"approx without date", store.KindFact, `{"text": "x", "approx": true}`, approxErr.Error()},
		{"coach note without reason", store.KindCoachNote, `{"text": "x"}`, "a coach_note needs a reason"},
		{"coach note blank reason", store.KindCoachNote, `{"text": "x", "reason": "  "}`, "a coach_note needs a reason"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeMemory{memories: []store.Memory{chatEntry(test.kind)}}
			handler, cookie := memoryHandler(t, fake)

			rec := send(handler, cookie, http.MethodPut, "/api/memory/7", test.body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			var got map[string]string
			decode(t, rec, &got)
			if got["error"] != test.message {
				t.Fatalf("error = %q, want %q", got["error"], test.message)
			}
			if fake.edits != 0 {
				t.Fatal("edited despite the failed check")
			}
		})
	}
}

func TestPutMemoryBlockEntry(t *testing.T) {
	block := store.Memory{ID: 11, Key: "goal", Kind: store.KindFact, Source: store.SourceBlock, Text: "x"}
	tests := []struct {
		name string
		path string
	}{
		{"block entry", "/api/memory/11"},
		{"unknown id", "/api/memory/99"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeMemory{memories: []store.Memory{block}}
			handler, cookie := memoryHandler(t, fake)

			rec := send(handler, cookie, http.MethodPut, test.path, `{"text": "new"}`)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", rec.Code)
			}
			if fake.edits != 0 {
				t.Fatal("edited a block entry")
			}
		})
	}
}

func TestPutMemoryBadID(t *testing.T) {
	handler, cookie := memoryHandler(t, &fakeMemory{})

	rec := send(handler, cookie, http.MethodPut, "/api/memory/abc", `{"text": "x"}`)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDeleteMemory(t *testing.T) {
	fake := &fakeMemory{}
	handler, cookie := memoryHandler(t, fake)

	rec := send(handler, cookie, http.MethodDelete, "/api/memory/7", "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if fake.gotDeleteID != 7 {
		t.Fatalf("deleted %d, want 7", fake.gotDeleteID)
	}

	fake.deleteErr = store.ErrNotFound
	rec = send(handler, cookie, http.MethodDelete, "/api/memory/11", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a block entry", rec.Code)
	}
}

func TestMemoryServerErrors(t *testing.T) {
	boom := errors.New("boom")
	entry := []store.Memory{chatEntry(store.KindFact)}
	tests := []struct {
		name   string
		fake   *fakeMemory
		method string
		path   string
		body   string
	}{
		{"about me read", &fakeMemory{readErr: boom}, http.MethodGet, "/api/memory", ""},
		{"memories read", &fakeMemory{memoriesErr: boom}, http.MethodGet, "/api/memory", ""},
		{"versions read", &fakeMemory{versionsErr: boom}, http.MethodGet, "/api/memory/me/versions", ""},
		{"save", &fakeMemory{saveErr: boom}, http.MethodPut, "/api/memory/me", `{"text": "x"}`},
		{"split again", &fakeMemory{splitErr: boom}, http.MethodPost, "/api/memory/me/split", ""},
		{"edit read", &fakeMemory{memoriesErr: boom}, http.MethodPut, "/api/memory/7", `{"text": "x"}`},
		{"edit", &fakeMemory{memories: entry, editErr: boom}, http.MethodPut, "/api/memory/7", `{"text": "x"}`},
		{"delete", &fakeMemory{deleteErr: boom}, http.MethodDelete, "/api/memory/7", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, cookie := memoryHandler(t, test.fake)

			rec := send(handler, cookie, test.method, test.path, test.body)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
		})
	}
}

func TestDeleteMemoryBadID(t *testing.T) {
	handler, cookie := memoryHandler(t, &fakeMemory{})

	rec := send(handler, cookie, http.MethodDelete, "/api/memory/abc", "")

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestMemoryRoutesNeedLogin(t *testing.T) {
	handler, _ := memoryHandler(t, &fakeMemory{})
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/memory"},
		{http.MethodGet, "/api/memory/me/versions"},
		{http.MethodPut, "/api/memory/me"},
		{http.MethodPost, "/api/memory/me/split"},
		{http.MethodPut, "/api/memory/7"},
		{http.MethodDelete, "/api/memory/7"},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			rec := send(handler, nil, route.method, route.path, `{"text": "x"}`)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
		})
	}
}

// fakeWaker records, at each Wake, how many memory_archive pieces were
// pending then.
type fakeWaker struct {
	t       *testing.T
	db      *store.Store
	history []int
}

func (waker *fakeWaker) Wake() {
	pieces, err := waker.db.PendingDocuments(waker.t.Context(), "embed-model", 100)
	if err != nil {
		waker.t.Errorf("PendingDocuments: %v", err)
	}
	count := 0
	for _, piece := range pieces {
		if piece.Kind == store.KindMemoryArchive {
			count++
		}
	}
	waker.history = append(waker.history, count)
}

// liveMemoryHandler returns the app over the real store, a splitter without a
// model and a fake waker, with a logged-in cookie.
func liveMemoryHandler(t *testing.T) (http.Handler, *http.Cookie, *store.Store, *fakeWaker) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	splitter := memory.NewSplitter(db, nil, time.UTC, time.Now)
	waker := &fakeWaker{t: t, db: db}
	handler := server.New(
		testConfig(t),
		testFiles(),
		&fakeData{},
		&fakeChat{},
		server.NewLiveMemory(splitter, db, waker, time.Now),
		&fakeSearch{},
	)
	return handler, loggedInCookie(t, handler), db, waker
}

// addChatEntry saves a chat entry through a remember row and returns its
// /api/memory path.
func addChatEntry(t *testing.T, db *store.Store) string {
	t.Helper()
	chat, _, err := db.CreateChat(t.Context(), "t", store.Message{Role: "user", CreatedAt: time.Now()})
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	_, err = db.AddMessageWithMemory(
		t.Context(),
		store.Message{ChatID: chat.ID, Turn: 1, Role: "tool", CreatedAt: time.Now()},
		store.MemoryChange{Remember: &store.Memory{Key: "knee", Kind: store.KindFact, Text: "old"}},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	entries, err := db.Memories(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatalf("memories = %+v, %v", entries, err)
	}
	return "/api/memory/" + strconv.FormatInt(entries[0].ID, 10)
}

// TestMemoryEditWakes checks an edit and a delete wake the embedder once
// their memory_archive piece is stored, and a failed one does not (Review
// Focus 5).
func TestMemoryEditWakes(t *testing.T) {
	handler, cookie, db, waker := liveMemoryHandler(t)
	path := addChatEntry(t, db)

	edit := send(handler, cookie, http.MethodPut, path, `{"text": "new"}`)
	unknown := send(handler, cookie, http.MethodDelete, "/api/memory/9999", "")
	deleted := send(handler, cookie, http.MethodDelete, path, "")

	if edit.Code != http.StatusNoContent || unknown.Code != http.StatusNotFound || deleted.Code != http.StatusNoContent {
		t.Fatalf("statuses = %d, %d, %d; want 204, 404, 204", edit.Code, unknown.Code, deleted.Code)
	}
	if !reflect.DeepEqual(waker.history, []int{1, 2}) {
		t.Errorf("pending memory_archive pieces at each wake = %v, want 1, 2", waker.history)
	}
}

// TestLiveMemory runs the routes over the real store and a splitter without a
// model: the save is stored pending, the edit archives the old entry.
func TestLiveMemory(t *testing.T) {
	handler, cookie, db, _ := liveMemoryHandler(t)

	rec := send(handler, cookie, http.MethodPut, "/api/memory/me", `{"text": "  hello  "}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("save status = %d: %s", rec.Code, rec.Body)
	}
	rec = do(handler, dataRequest(http.MethodGet, "/api/memory", cookie))

	var got struct {
		AboutMe struct {
			Text        string `json:"text"`
			SplitStatus string `json:"split_status"`
		} `json:"about_me"`
	}
	decode(t, rec, &got)
	if got.AboutMe.Text != "hello" || got.AboutMe.SplitStatus != store.SplitPending {
		t.Fatalf("about_me = %+v, want trimmed and pending", got.AboutMe)
	}
	rec = send(handler, cookie, http.MethodPost, "/api/memory/me/split", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("split again status = %d, want 409", rec.Code)
	}
	rec = do(handler, dataRequest(http.MethodGet, "/api/memory/me/versions", cookie))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"text":"hello"`) {
		t.Fatalf("versions = %d %s", rec.Code, rec.Body)
	}
	rec = send(handler, cookie, http.MethodDelete, "/api/memory/5", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete unknown status = %d, want 404", rec.Code)
	}

	path := addChatEntry(t, db)
	rec = send(handler, cookie, http.MethodPut, path, `{"text": "new", "archive_reason": "fix"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("edit status = %d: %s", rec.Code, rec.Body)
	}
	rec = send(handler, cookie, http.MethodPut, "/api/memory/9999", `{"text": "x"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("edit unknown status = %d, want 404", rec.Code)
	}
	rec = send(handler, cookie, http.MethodDelete, path, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body)
	}
	if left, err := db.Memories(t.Context()); err != nil || len(left) != 0 {
		t.Fatalf("memories after delete = %+v, %v", left, err)
	}
}

func TestPutMemoryJoinsLineBreaks(t *testing.T) {
	for _, text := range []string{`a\nb`, `a\r\nb`, `  a b\n`} {
		fake := &fakeMemory{memories: []store.Memory{chatEntry(store.KindFact)}}
		handler, cookie := memoryHandler(t, fake)

		rec := send(handler, cookie, http.MethodPut, "/api/memory/7", `{"text": "`+text+`"}`)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
		}
		if fake.gotEdit.Text != "a b" {
			t.Errorf("text = %q, want %q", fake.gotEdit.Text, "a b")
		}
	}
}

func TestPutMemoryReasonRules(t *testing.T) {
	fake := &fakeMemory{memories: []store.Memory{chatEntry(store.KindCoachNote)}}
	handler, cookie := memoryHandler(t, fake)

	rec := send(handler, cookie, http.MethodPut, "/api/memory/7", `{"text": "x", "reason": "a\nb"}`)
	if rec.Code != http.StatusNoContent || fake.gotEdit.Reason != "a b" {
		t.Fatalf("status = %d reason = %q, want 204 and %q", rec.Code, fake.gotEdit.Reason, "a b")
	}

	rec = send(handler, cookie, http.MethodPut, "/api/memory/7", `{"text": "x", "reason": "`+strings.Repeat("ă", 300)+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("300 characters: status = %d, want 204: %s", rec.Code, rec.Body)
	}

	edits := fake.edits
	rec = send(handler, cookie, http.MethodPut, "/api/memory/7", `{"text": "x", "reason": "`+strings.Repeat("a", 301)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("301 characters: status = %d, want 400", rec.Code)
	}
	var got map[string]string
	decode(t, rec, &got)
	if got["error"] != "reason is 301 characters, over 300" || fake.edits != edits {
		t.Fatalf("error = %q edits = %d, want the reason message and no edit", got["error"], fake.edits)
	}
}
