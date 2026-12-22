package memories_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

var testZone = time.FixedZone("test", 2*60*60)

// fakeModel answers each ForceTool call with the next handler's result.
type fakeModel struct {
	mutex    sync.Mutex
	handlers []func(ctx context.Context) (llmconnector.Reply, error)
	messages [][]llmconnector.Message
	tools    []llmconnector.Tool
}

func (model *fakeModel) ForceTool(ctx context.Context, messages []llmconnector.Message, tool llmconnector.Tool) (llmconnector.Reply, error) {
	model.mutex.Lock()
	model.messages = append(model.messages, messages)
	model.tools = append(model.tools, tool)
	handler := model.handlers[0]
	if len(model.handlers) > 1 {
		model.handlers = model.handlers[1:]
	}
	model.mutex.Unlock()
	return handler(ctx)
}

func (model *fakeModel) calls() int {
	model.mutex.Lock()
	defer model.mutex.Unlock()
	return len(model.messages)
}

func replying(reply llmconnector.Reply, err error) func(context.Context) (llmconnector.Reply, error) {
	return func(context.Context) (llmconnector.Reply, error) { return reply, err }
}

func entriesReply(entries ...map[string]any) llmconnector.Reply {
	arguments, _ := json.Marshal(map[string]any{"entries": entries}) // a map of plain values always encodes
	return argumentsReply(string(arguments))
}

func argumentsReply(arguments string) llmconnector.Reply {
	return llmconnector.Reply{ToolCalls: []llmconnector.ToolCall{{ID: "1", Name: "save_entries", Arguments: arguments}}}
}

func entry(key, text string) map[string]any {
	return map[string]any{"key": key, "text": text}
}

func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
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

func newSplitter(database *db.DB, model memories.Model) *memories.Splitter {
	now := func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	return memories.NewSplitter(database, model, testZone, now)
}

func newest(t *testing.T, database *db.DB) memories.AboutMe {
	t.Helper()
	version, err := memories.GetNewestAboutMe(t.Context(), database)
	if err != nil {
		t.Fatalf("GetNewestAboutMe: %v", err)
	}
	return version
}

func storedEntries(t *testing.T, database *db.DB) []memories.Memory {
	t.Helper()
	list, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	return list
}

// failedWith saves text, runs the splitter against model and returns the
// failed version.
func failedWith(t *testing.T, model *fakeModel) memories.AboutMe {
	t.Helper()
	version, _ := failedWithErrors(t, model)
	return version
}

// failedWithErrors is failedWith, also returning the model error rows.
func failedWithErrors(t *testing.T, model *fakeModel) (memories.AboutMe, []errorlog.Error) {
	t.Helper()
	var version memories.AboutMe
	var rows []errorlog.Error
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "I run."); err != nil {
			t.Fatalf("Save: %v", err)
		}
		synctest.Wait()
		splitter.Shutdown()
		version = newest(t, database)
		var err error
		if rows, err = errorlog.Recent(t.Context(), database.SQL(), "model", 10); err != nil {
			t.Fatalf("Errors: %v", err)
		}
	})
	if version.SplitStatus != memories.SplitFailed {
		t.Fatalf("status = %q, want failed", version.SplitStatus)
	}
	return version, rows
}

func TestSplitWritesEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		if _, err := memories.AddAboutMe(t.Context(), database, "old", time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := memories.WriteSplit(t.Context(), database, 1, []memories.Memory{{Key: "zeta", Text: "Old fact"}}); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(
				entry("goal", "Run a marathon"),
				map[string]any{"key": "injury", "text": "Sore ankle", "date": "2026-03-01", "approx": true},
			), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "  Marathon goal. Sore ankle since March.  "); err != nil {
			t.Fatalf("Save: %v", err)
		}
		synctest.Wait()
		splitter.Shutdown()

		version := newest(t, database)
		if version.SplitStatus != memories.SplitDone || version.Text != "Marathon goal. Sore ankle since March." {
			t.Errorf("version = %+v", version)
		}
		got := storedEntries(t, database)
		if len(got) != 2 || got[0].Key != "goal" || got[1].Key != "injury" {
			t.Fatalf("memories = %+v", got)
		}
		if got[1].Date != "2026-03-01 00:00:00" || !got[1].Approx || got[0].AboutMeID != version.ID {
			t.Errorf("injury = %+v", got[1])
		}
	})
}

func TestSplitRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		if _, err := memories.AddAboutMe(t.Context(), database, "old", time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := memories.WriteSplit(t.Context(), database, 1, []memories.Memory{{Key: "zeta", Text: "Old fact"}}); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "Run a marathon")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "Marathon goal. Sore ankle since March."); err != nil {
			t.Fatalf("Save: %v", err)
		}
		synctest.Wait()
		splitter.Shutdown()

		if model.tools[0].Name != "save_entries" || !strings.Contains(string(model.tools[0].Parameters), "\"required\": [\n    \"entries\"\n  ]") {
			t.Errorf("tool = %+v", model.tools[0])
		}
		prompt := model.messages[0][0]
		if len(model.messages[0]) != 1 || prompt.Role != "system" {
			t.Fatalf("messages = %+v", model.messages[0])
		}
		for _, want := range []string{
			"Now: 2026-12-09 12:00:00 (local time).",
			"- zeta: Old fact",
			"Marathon goal. Sore ankle since March.",
		} {
			if !strings.Contains(prompt.Content, want) {
				t.Errorf("prompt lacks %q:\n%s", want, prompt.Content)
			}
		}
	})
}

func TestPromptWithoutEntriesSaysNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "x")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if !strings.Contains(model.messages[0][0].Content, "Current entries:\n(none)\n") {
			t.Errorf("prompt:\n%s", model.messages[0][0].Content)
		}
	})
}

// TestSplitPromptDateRuleIsOneLine checks the date rule reaches the model as
// one line: how the code wraps its lines must not change the model's text.
func TestSplitPromptDateRuleIsOneLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "x")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		want := "\n- date: when the thing became true, YYYY-MM-DD HH:MM:SS or YYYY-MM-DD. Leave it out when the text " +
			"gives no time. Set approx true when you worked the date out from vague words (\"since March\", \"last year\").\n"
		if !strings.Contains(model.messages[0][0].Content, want) {
			t.Errorf("prompt lacks the one-line date rule:\n%s", model.messages[0][0].Content)
		}
	})
}

func TestSaveWhileSplitRunsOnlyNewestWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		release := make(chan struct{})
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			func(context.Context) (llmconnector.Reply, error) {
				<-release
				return entriesReply(entry("first", "From version one")), nil
			},
			replying(entriesReply(entry("second", "From version two")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "one"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := splitter.Save(t.Context(), "two"); err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		splitter.Shutdown()

		got := storedEntries(t, database)
		if len(got) != 1 || got[0].Key != "second" {
			t.Errorf("memories = %+v", got)
		}
		versions, err := memories.GetAboutMeVersions(t.Context(), database)
		if err != nil {
			t.Fatal(err)
		}
		if versions[0].SplitStatus != memories.SplitPending || versions[1].SplitStatus != memories.SplitDone {
			t.Errorf("versions = %+v", versions)
		}
		if model.calls() != 2 {
			t.Errorf("calls = %d, want 2", model.calls())
		}
	})
}

func TestShutdownMidSplitLeavesPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			func(ctx context.Context) (llmconnector.Reply, error) {
				<-ctx.Done()
				return llmconnector.Reply{}, ctx.Err()
			},
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if version := newest(t, database); version.SplitStatus != memories.SplitPending || version.SplitError != "" {
			t.Errorf("version = %+v", version)
		}

		next := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "x")), nil),
		}}
		again := newSplitter(database, next)
		again.Start()
		synctest.Wait()
		again.Shutdown()
		if version := newest(t, database); version.SplitStatus != memories.SplitDone {
			t.Errorf("status after restart = %q", version.SplitStatus)
		}
	})
}

func TestSplitWithoutToolCallFails(t *testing.T) {
	version := failedWith(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(llmconnector.Reply{Content: "sure"}, nil),
	}})
	if version.SplitError != "the model did not call save_entries" {
		t.Errorf("error = %q", version.SplitError)
	}
}

func TestSplitKeepsOldEntriesOnFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		if _, err := memories.AddAboutMe(t.Context(), database, "old", time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := memories.WriteSplit(t.Context(), database, 1, []memories.Memory{{Key: "old_one", Text: "Old"}}); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(llmconnector.Reply{}, nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "new"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if got := storedEntries(t, database); len(got) != 1 || got[0].Key != "old_one" {
			t.Errorf("memories = %+v", got)
		}
	})
}

func TestSplitBadArgumentsFails(t *testing.T) {
	version := failedWith(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(argumentsReply("{not json"), nil),
	}})
	if version.SplitError != "arguments are not valid JSON" {
		t.Errorf("error = %q", version.SplitError)
	}
}

func TestSplitBadEntryFails(t *testing.T) {
	version := failedWith(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(entriesReply(entry("goal", "ok"), entry("long", strings.Repeat("x", 301))), nil),
	}})
	if want := "entry 2: text is 301 characters, over 300"; version.SplitError != want {
		t.Errorf("error = %q, want %q", version.SplitError, want)
	}
}

func TestSplitDuplicateKeyFails(t *testing.T) {
	version := failedWith(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(entriesReply(entry("goal", "a"), entry("other", "b"), entry("goal", "c")), nil),
	}})
	if want := `entry 3: key "goal" is used twice`; version.SplitError != want {
		t.Errorf("error = %q, want %q", version.SplitError, want)
	}
}

func TestSplitNoEntriesFails(t *testing.T) {
	version := failedWith(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(entriesReply(), nil),
	}})
	if version.SplitError != "no entries for a non-empty block" {
		t.Errorf("error = %q", version.SplitError)
	}
}

func TestSplitProviderErrorFails(t *testing.T) {
	providerErr := &llmconnector.ProviderError{Status: 429, Code: "rate", Message: "slow down", Body: `{"error":"slow down"}`}
	version, rows := failedWithErrors(t, &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
		replying(llmconnector.Reply{}, providerErr),
	}})
	if version.SplitError != providerErr.Error() {
		t.Errorf("error = %q, want %q", version.SplitError, providerErr.Error())
	}
	if len(rows) != 1 || rows[0].Code != "split_failed" || rows[0].Detail != providerErr.Body || rows[0].LinkID != version.ID {
		t.Errorf("rows = %+v", rows)
	}
}

func TestSplitAgainRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(llmconnector.Reply{}, errors.New("boom")),
			replying(entriesReply(entry("goal", "x")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if version := newest(t, database); version.SplitStatus != memories.SplitFailed {
			t.Fatalf("status = %q, want failed", version.SplitStatus)
		}
		if err := splitter.SplitAgain(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if version := newest(t, database); version.SplitStatus != memories.SplitDone {
			t.Errorf("status = %q, want done", version.SplitStatus)
		}
		if err := splitter.SplitAgain(t.Context()); !errors.Is(err, memories.ErrNotFailed) {
			t.Errorf("SplitAgain on done = %v, want ErrNotFailed", err)
		}
	})
}

func TestNotConnectedSaveStaysPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		splitter := newSplitter(database, nil)
		if splitter.Connected() {
			t.Error("Connected() = true without a model")
		}
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if version := newest(t, database); version.SplitStatus != memories.SplitPending {
			t.Errorf("status = %q, want pending", version.SplitStatus)
		}
	})
}

func TestSaveEmptyTextNoCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(llmconnector.Reply{}, errors.New("must not be called")),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), " \n\t "); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if version := newest(t, database); version.Text != "" || version.SplitStatus != memories.SplitDone {
			t.Errorf("version = %+v", version)
		}
		if model.calls() != 0 {
			t.Errorf("calls = %d, want 0", model.calls())
		}
	})
}

func TestClosedStoreErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Close(); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(llmconnector.Reply{}, errors.New("must not be called")),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		synctest.Wait()
		splitter.Shutdown()
		if err := splitter.Save(t.Context(), "text"); err == nil {
			t.Error("Save on a closed store succeeded")
		}
		if model.calls() != 0 {
			t.Errorf("calls = %d, want 0", model.calls())
		}
	})
}

func TestStoreFailureWhileSplittingStopsTheRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			func(context.Context) (llmconnector.Reply, error) {
				_ = database.Close() // the test closes the store on purpose; the close error adds nothing
				return entriesReply(entry("goal", "x")), nil
			},
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "text"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		splitter.Shutdown()
		if model.calls() != 1 {
			t.Errorf("calls = %d, want 1", model.calls())
		}
	})
}

func TestSplitJoinsLineBreaks(t *testing.T) {
	for _, text := range []string{"a\nb", "a\r\nb", "  a b\n"} {
		synctest.Test(t, func(t *testing.T) {
			database := openStore(t)
			model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
				replying(entriesReply(entry("goal", text)), nil),
			}}
			splitter := newSplitter(database, model)
			splitter.Start()
			if err := splitter.Save(t.Context(), "I run."); err != nil {
				t.Fatalf("Save: %v", err)
			}
			synctest.Wait()
			splitter.Shutdown()
			list := storedEntries(t, database)
			if len(list) != 1 || list[0].Text != "a b" {
				t.Errorf("memories = %+v, want one entry with text %q", list, "a b")
			}
		})
	}
}

func TestSaveUnchangedTextDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "run")), nil),
			replying(llmconnector.Reply{}, errors.New("must not be called")),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		if err := splitter.Save(t.Context(), "I run."); err != nil {
			t.Fatalf("Save: %v", err)
		}
		synctest.Wait()
		if err := splitter.Save(t.Context(), "  I run.\n"); err != nil {
			t.Fatalf("second Save: %v", err)
		}
		synctest.Wait()
		splitter.Shutdown()
		versions, err := memories.GetAboutMeVersions(t.Context(), database)
		if err != nil {
			t.Fatalf("GetAboutMeVersions: %v", err)
		}
		if len(versions) != 1 {
			t.Errorf("versions = %d, want 1", len(versions))
		}
		if model.calls() != 1 {
			t.Errorf("calls = %d, want 1", model.calls())
		}
	})
}

func TestSaveChangedTextAddsVersionAndSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database := openStore(t)
		model := &fakeModel{handlers: []func(context.Context) (llmconnector.Reply, error){
			replying(entriesReply(entry("goal", "run")), nil),
			replying(entriesReply(entry("goal", "run more")), nil),
		}}
		splitter := newSplitter(database, model)
		splitter.Start()
		for _, text := range []string{"I run.", "I run more."} {
			if err := splitter.Save(t.Context(), text); err != nil {
				t.Fatalf("Save: %v", err)
			}
			synctest.Wait()
		}
		splitter.Shutdown()
		versions, err := memories.GetAboutMeVersions(t.Context(), database)
		if err != nil {
			t.Fatalf("GetAboutMeVersions: %v", err)
		}
		if len(versions) != 2 || model.calls() != 2 {
			t.Errorf("versions = %d, calls = %d, want 2 and 2", len(versions), model.calls())
		}
	})
}
