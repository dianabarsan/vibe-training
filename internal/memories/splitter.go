package memories

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// Model is the part of the LLM client the splitter uses.
type Model interface {
	ForceTool(ctx context.Context, messages []llmconnector.Message, tool llmconnector.Tool) (llmconnector.Reply, error)
}

const (
	saveEntriesTool = "save_entries"
	codeBadSplit    = "bad_split"
	codeSplitFailed = "split_failed"
	localTime       = "2006-01-02 15:04:05"
)

const saveEntriesDescription = "Saves the entries split from the about-me text. " +
	"Each: key, text (max 300 characters), date (optional, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD), approx (only with date)."

const saveEntriesSchema = `{
  "type": "object",
  "properties": {
    "entries": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "key": {"type": "string"},
          "text": {"type": "string"},
          "date": {"type": "string"},
          "approx": {"type": "boolean"}
        },
        "required": [
          "key",
          "text"
        ]
      }
    }
  },
  "required": [
    "entries"
  ]
}`

// splitPrompt is sent to the model as written: its lines are not wrapped
// for line length, because a line break changes the model's text.
//
//nolint:lll // model text, not code
const splitPrompt = `Split my about-me text into memory entries and save them with save_entries.

Now: %s (local time).

Rules:
- One entry per topic: goal, an injury, training style, a preference. Keep my wording; shorten only to fit 300 characters.
- Keys: lowercase letters, digits and _, starting with a letter, at most 40 characters. Keys name the topic (goal, injury_ankle, long_run_day).
- Reuse a key from the current entries below when the topic matches.
- Leave nothing out: every statement in my text goes into some entry.
- date: when the thing became true, YYYY-MM-DD HH:MM:SS or YYYY-MM-DD. Leave it out when the text gives no time. Set approx true when you worked the date out from vague words ("since March", "last year").

Current entries:
%s

My about-me text:
%s`

// Splitter splits the newest about-me version into memory entries in the
// background, one split at a time.
type Splitter struct {
	database *db.DB
	model    Model
	location *time.Location
	now      func() time.Time

	wake   chan struct{}
	cancel context.CancelFunc
	group  sync.WaitGroup
}

// NewSplitter returns a splitter. A nil model means the LLM is not
// connected: versions stay pending.
func NewSplitter(database *db.DB, model Model, location *time.Location, now func() time.Time) *Splitter {
	return &Splitter{
		database: database,
		model:    model,
		location: location,
		now:      now,
		wake:     make(chan struct{}, 1),
	}
}

// Connected reports whether a model is set.
func (splitter *Splitter) Connected() bool {
	return splitter.model != nil
}

// Start runs the loop and wakes it once, so a pending newest version is split.
func (splitter *Splitter) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	splitter.cancel = cancel
	splitter.group.Go(func() {
		splitter.run(ctx)
	})
	splitter.wakeUp()
}

// Shutdown cancels a running call and waits for the loop to end.
func (splitter *Splitter) Shutdown() {
	if splitter.cancel != nil {
		splitter.cancel()
	}
	splitter.group.Wait()
}

// Save stores text (trimmed) as the newest about-me version and wakes the loop.
func (splitter *Splitter) Save(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	newest, err := GetNewestAboutMe(ctx, splitter.database)
	switch {
	case err == nil:
		if newest.Text == text {
			return nil
		}
	case !errors.Is(err, db.ErrNotFound):
		return err
	}
	if _, err := AddAboutMe(ctx, splitter.database, text, splitter.now()); err != nil {
		return err
	}
	splitter.wakeUp()
	return nil
}

// SplitAgain sets a failed newest version back to pending and wakes the loop.
func (splitter *Splitter) SplitAgain(ctx context.Context) error {
	if err := RetrySplit(ctx, splitter.database); err != nil {
		return err
	}
	splitter.wakeUp()
	return nil
}

func (splitter *Splitter) wakeUp() {
	select {
	case splitter.wake <- struct{}{}:
	default:
	}
}

func (splitter *Splitter) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-splitter.wake:
			splitter.splitPending(ctx)
		}
	}
}

// splitPending splits the newest version while it is pending. A result for a
// version that is no longer newest is dropped by the store; the next round
// then sees the newer version.
func (splitter *Splitter) splitPending(ctx context.Context) {
	if splitter.model == nil {
		return
	}
	for ctx.Err() == nil {
		version, err := GetNewestAboutMe(ctx, splitter.database)
		if errors.Is(err, db.ErrNotFound) {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("read newest about-me version", "error", err)
			}
			return
		}
		if version.SplitStatus != SplitPending {
			return
		}
		if err := splitter.split(ctx, version); err != nil {
			if ctx.Err() == nil {
				slog.Error("record split result", "about_me_id", version.ID, "error", err)
			}
			return
		}
	}
}

// split asks the model to split version and records the outcome. A cancelled
// call records nothing.
func (splitter *Splitter) split(ctx context.Context, version AboutMe) error {
	prompt, err := splitter.prompt(ctx, version.Text)
	if err != nil {
		return err
	}
	reply, err := splitter.model.ForceTool(
		ctx,
		[]llmconnector.Message{{Role: "system", Content: prompt}},
		llmconnector.Tool{
			Name:        saveEntriesTool,
			Description: saveEntriesDescription,
			Parameters:  json.RawMessage(saveEntriesSchema),
		},
	)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		failure := errorlog.Error{Code: codeSplitFailed, Message: err.Error()}
		if providerErr, ok := errors.AsType[*llmconnector.ProviderError](err); ok {
			failure.Detail = providerErr.Body
		}
		return splitter.fail(ctx, version.ID, failure)
	}
	entries, err := splitter.entries(reply)
	if err != nil {
		return splitter.fail(ctx, version.ID, errorlog.Error{Code: codeBadSplit, Message: err.Error()})
	}
	_, err = WriteSplit(ctx, splitter.database, version.ID, entries)
	return err
}

func (splitter *Splitter) fail(ctx context.Context, versionID int64, failure errorlog.Error) error {
	failure.At = splitter.now()
	_, err := FailSplit(ctx, splitter.database, versionID, failure)
	return err
}

func (splitter *Splitter) prompt(ctx context.Context, block string) (string, error) {
	entries, err := GetMemories(ctx, splitter.database)
	if err != nil {
		return "", err
	}
	slices.SortStableFunc(
		entries,
		func(first, second Memory) int {
			return cmp.Compare(first.Key, second.Key)
		},
	)
	lines := make([]string, 0, len(entries))
	for _, memory := range entries {
		lines = append(lines, "- "+memory.Key+": "+memory.Text)
	}
	current := "(none)"
	if len(lines) > 0 {
		current = strings.Join(lines, "\n")
	}
	now := splitter.now().In(splitter.location).Format(localTime)
	return fmt.Sprintf(splitPrompt, now, current, block), nil
}

// splitEntry is one entry of a save_entries call.
type splitEntry struct {
	Key    string `json:"key"`
	Text   string `json:"text"`
	Date   string `json:"date"`
	Approx bool   `json:"approx"`
}

// entries reads and checks the save_entries call of reply.
func (splitter *Splitter) entries(reply llmconnector.Reply) ([]Memory, error) {
	var call *llmconnector.ToolCall
	for index := range reply.ToolCalls {
		if reply.ToolCalls[index].Name == saveEntriesTool {
			call = &reply.ToolCalls[index]
			break
		}
	}
	if call == nil {
		return nil, errors.New("the model did not call save_entries")
	}
	var arguments struct {
		Entries []splitEntry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &arguments); err != nil {
		return nil, errors.New("arguments are not valid JSON")
	}
	if len(arguments.Entries) == 0 {
		return nil, errors.New("no entries for a non-empty block")
	}
	return checkSplitEntries(arguments.Entries)
}

// checkSplitEntries checks every entry and that no key is used twice.
func checkSplitEntries(found []splitEntry) ([]Memory, error) {
	seen := make(map[string]bool, len(found))
	entries := make([]Memory, 0, len(found))
	for index, entry := range found {
		number := index + 1
		text := OneLine(entry.Text)
		date, err := CheckEntry(entry.Key, text, entry.Date, entry.Approx)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", number, err)
		}
		if seen[entry.Key] {
			return nil, fmt.Errorf("entry %d: key %q is used twice", number, entry.Key)
		}
		seen[entry.Key] = true
		entries = append(entries, Memory{
			Key:    entry.Key,
			Text:   text,
			Date:   date,
			Approx: entry.Approx,
		})
	}
	return entries, nil
}
