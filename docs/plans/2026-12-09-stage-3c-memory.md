# Stage 3c: Memory Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The model knows me across chats: my about-me block (split into entries by the model) and the facts and coach notes it saves with `remember` / `forget`, all shown and edited on a Memory page.

**Architecture:** Three new tables (`about_me`, `memories`, `memory_archive`). A new `internal/memory` package holds the entry checks and the background split worker, which calls the model with one forced tool (`save_entries`). The chat gets three tools (`remember`, `forget`, `get_about_me_history`) and memory lines in its system prompt; a memory tool's change is written in the same transaction as its tool row. The server gets the `/api/memory` routes; the web app gets a Memory page.

**Tech Stack:** Go 1.27 stdlib, SQLite (modernc) with goose, `testing/synctest`; React 19, TanStack Query.

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md` (approved). Stage 3 is four plans: 3a sync and errors (done), 3b chat with data (done), **3c memory (this plan)**, 3d past search.

## Global Constraints

- Follow `docs/guidelines/go.md` and `docs/guidelines/react.md`: wrapped calls, signatures and literals put one argument per line; JSON literals one value per line (single-key and model-text JSON may stay on one line); build JSON with the encoder, never as strings.
- Standard SQL only, goose migrations; times in tables are TEXT, fixed-width RFC 3339 UTC, except entry dates (decision 7).
- Entry dates: `YYYY-MM-DD HH:MM:SS`, local time (`cfg.Location`), everywhere (decision 7).
- Character limits count characters (`utf8.RuneCountInString`), never bytes.
- No retries of database failures; no extra code for very unlikely cases.
- Tests use `testing/synctest` for goroutines and timers, never `time.Sleep`.
- Never run the app on 8080: the app is 47813, Vite 47814.
- Never write the owner's personal data into fixtures, docs or requests.
- The Memory page look is provisional (decision 31).

## Review Focus

1. A second save while a split runs: only the newest version's entries end up in `memories`; the older version stays `pending` (decision 13). Test in Task 3.
2. Shutdown or restart mid-split: no error row, the version stays `pending`, and the next start splits it (decision 12). Test in Task 3.
3. The model answers the split without calling `save_entries`, or with arguments that aren't JSON: the split fails with `bad_split`, old entries stay (decisions 14, 16). Test in Task 3.
4. Two `remember` calls on the same key in one round: the second replaces the first, and the archive holds the first, linked to the second's tool row. Test in Task 4.
5. Non-ASCII text at the limits: 300 characters of "ă" passes, 301 fails (runes, not bytes). Test in Task 2.

37. **Line breaks in entry text are joined with a space on save** (agreed, final review): in `remember`, the split and the page edit, each line break (`\r\n`, `\n`, `\r`) in an entry's text becomes one space before the checks and the write, so every entry stays one line in the prompt.

38. **An unchanged about-me save does nothing** (agreed, final review): if the trimmed text equals the newest version's text, `PUT /api/memory/me` answers 204 without storing a version or starting a split, whatever the split status (a failed split is retried with Split again, decision 15).

39. **An entry's reason gets the same rules as its text** (agreed, final review): in `remember` and the page edit, line breaks are joined with a space and the reason is trimmed (decision 37), and it is at most 300 characters (`reason is 412 characters, over 300`). A coach note still needs a non-empty reason.

## Picked with Diana while reading the plan (N1–N8)

All agreed (2026-12-09): the picks below.

- **N1. Memory tool writes:** the tool reads current memory to build its result; the change is applied in the same transaction as its tool row (`store.AddMessageWithMemory`), so `message_id` is set at once (decision 28). **Agreed.** Not chosen: write the memory first with no message id and fill it in after the row is saved (two writes).
- **N2. Package:** a new `internal/memory` package for the entry checks and the split worker, used by `chat` and `server`. **Agreed.** Not chosen: put both in `internal/chat`.
- **N3. Forced tool in the LLM client:** a new method `ForceTool(ctx, messages, tool)` that sends `tool_choice: {"type": "function", "function": {"name": ...}}`. **Agreed.** Not chosen: an options argument on `Chat`.
- **N4. Page edit of a chat entry:** updates the row in place (same id); `message_id` becomes empty, since no message saved this version. **Agreed.** Not chosen: keep the original `message_id`.
- **N5. Memory API answers:**
  - `PUT /api/memory/me` body `{"text": "..."}`, 16 KB body limit (like chat), text trimmed, empty after trimming = empty block (decision 18) → 204.
  - `PUT /api/memory/{id}` (decision 24 body) → 204; failed check → 400 `{"error": "<message>"}`; unknown id or a block entry → 404.
  - `DELETE /api/memory/{id}` → 204; unknown id or block entry → 404.
  - `POST /api/memory/me/split` → 204; 409 unless the newest version is `failed`.
  **Agreed.**
- **N6. "LLM not connected" on the Memory page:** read from the existing `GET /api/chats/status` (`llm_connected`); Split again is hidden without a key. **Agreed.** Not chosen: add a field to `GET /api/memory`.
- **N7. Split failure details:** provider failures are `split_failed` with `message` = the error text and `detail` = the provider's body. `bad_split` messages: "the model did not call save_entries", "arguments are not valid JSON", "no entries for a non-empty block", "entry 3: <check message>". A failure is recorded only while its version is the newest (like a success, decision 13). **Agreed.**
- **N8. Reason in the prompt:** shown as ". Reason: ..." for any chat entry that has one, facts included (facts may have an optional reason). **Agreed.** Not chosen: coach notes only.

## File Structure

- `internal/store/migrations/00009_memory.sql`: the three tables.
- `internal/store/aboutme.go`: versions and split state.
- `internal/store/memories.go`: entries, archive, chat and page changes.
- `internal/llm/client.go`: `ForceTool`.
- `internal/memory/check.go`: entry checks (decision 17).
- `internal/memory/splitter.go`: the split worker.
- `internal/chat/tools_memory.go`: `remember`, `forget`, `get_about_me_history`.
- `internal/chat/prompt.go`, `turn.go`, `service.go`, `tools.go`: memory in the prompt, memory changes saved with tool rows.
- `internal/server/memory.go`: the `/api/memory` routes.
- `cmd/vibe-training/main.go`: wiring and shutdown.
- `web/src/api/memory.ts`, `web/src/features/memory/MemoryPage.tsx`, `web/src/features/home/Home.tsx`, `web/src/Session.tsx`, `web/src/features/chat/rowText.ts`.
- `README.md`.

## Decisions

1. **Scope of 3c** (agreed): memory first, past search later in 3d. 3c covers about-me (the block, its versions, the split into entries), the model's facts and coach notes (`remember`, `forget`), `memory_archive`, memory in the prompt and the Memory page. Embeddings, `documents`, `search_past`, `get_chat` and the re-embed job wait for 3d; 3d indexes the archived rows that 3c leaves.
2. **`get_about_me_history()` is in 3c** (agreed): it reads `about_me` directly, with no embeddings.
3. **The split call uses a required tool call** (agreed): one tool, `save_entries(entries)`, sent with `tool_choice` forcing the call, so the provider checks the arguments against the schema. The LLM client gets a `tool_choice` option.
4. **The split returns `key`, `text`, `date` and `approx` per entry** (agreed): the model works out when each thing became true ("since March" → `2026-03-01`, `approx: true`), the same fields as chat entries.
5. **Block entries have `kind = fact`** (agreed): `source = block` tells them apart from chat facts; no third kind.
6. **A block entry without a date stays undated** (agreed): `date` is optional in `save_entries`; with none, `date` and `approx` stay empty. `approx` only with a date.
7. **Entry dates use `YYYY-MM-DD HH:MM:SS`, local time** (agreed, consistent with the data tools): `remember` without a date gets the moment of saving; a day-only date from the model is stored as `00:00:00`. Same format in `save_entries`, storage and the prompt.
8. **Memory goes in the system prompt as plain lines** (agreed), after the rules:
   ```
   Memory:
   About me (from my block):
   - goal: Half marathon on 12 April, under 1:50
   - injury_ankle: Left ankle sore since March, no hills (since 2026-03-01 00:00:00, approx)
   From chats:
   - bench_default (fact): Bench press default 40 kg (since 2026-11-02 18:20:11)
   - easy_target (coach note): Easy pace 6:00/km, app says 6:10. Reason: HR falling at the same pace (since 2026-11-20 19:05:42)
   ```
   A clash shows as the same key under both headings.
9. **Memory lines are sorted by key, A to Z, within each group** (agreed).
10. **An empty group is left out of the prompt** (agreed), and the whole `Memory:` section when both groups are empty.
11. **The split runs in the background** (agreed): `PUT /api/memory/me` stores the version and returns at once. The page does not poll (decision 30): it shows the split state as of when it loaded; reload to see the result.
12. **Split state lives on `about_me`** (agreed): `split_status` (`pending`, `done`, `failed`) and `split_error_id` → `errors`. A new version starts `pending`; at start the server splits the newest version if it is `pending` (this covers a save without a key). `GET /api/memory` returns `"split": {"status": ..., "error": ...}`; the page shows `pending` as "Splitting…" (or "not split yet: LLM not connected" without a key) and `failed` as "split failed: <message>".
13. **Only the newest version's split writes entries** (agreed): one split runs at a time. A split writes its entries only if its version is still the newest, checked and written in one transaction; otherwise its result is dropped and the newest version is split next. No cancelling. An older version whose split never wrote stays `pending`; the page and the start-up check only look at the newest version.
14. **Old block entries stay until a split succeeds** (agreed): the successful split replaces the `source = block` rows in its transaction; while the newest version is `pending` or `failed`, chats see the previous entries.
15. **A failed split is retried with a "Split again" button** (agreed): it calls `POST /api/memory/me/split`, which sets the newest version back to `pending` and splits it again. No new version; no automatic retry.
16. **An invalid split entry fails the whole split** (agreed): status `failed`, an `errors` row (type `model`, code `bad_split`) whose message names the problem ("entry 3: text is 412 characters, over 300"); the old entries stay (decision 14) and Split again retries.
17. **Entry checks** (agreed), for `save_entries` and `remember`:
   - `key`: lowercase letters, digits and `_`, starting with a letter, at most 40 characters
   - `text`: 1 to 300 characters
   - no key twice in one split
   - `date`: `YYYY-MM-DD HH:MM:SS` or `YYYY-MM-DD`
   - `approx` only with a date
   - at least one entry for a non-empty block
18. **An empty block can be saved** (agreed): a new empty version, no model call; the block entries are removed in the same transaction and the status is `done`.
19. **The split call sees the block and the current entries** (agreed): the chat entries and the previous block entries, keys and texts, with the instruction to reuse a key when the topic matches.
20. **`remember` returns the key and the replaced text** (agreed): `{"saved": "easy_target", "replaced": "Easy pace 6:10/km"}`, or `{"saved": "easy_target"}` for a new key. `forget` returns `{"removed": "<text>"}`.
21. **Chat action lines for memory tools** (agreed): `Saved <key>: <text>` for `remember`, `Forgot <key>: <reason>` for `forget`. A coach note's reason is not on the line; the Memory page shows it.
22. **Memory tools reuse the existing error codes** (agreed): a failed check or a missing coach-note reason → `bad_arguments`; `forget` on an unknown key → `not_found`, and on a block-only key → `not_found` with "<key> is from your about-me block; only you can change it".
23. **Block entries are read-only on the Memory page** (agreed): they show under the block as the split result; to change one, edit the block.
24. **Editing a chat entry changes text, reason, date and approx** (agreed); key and kind stay fixed. Request: `{"text", "reason", "date", "approx", "archive_reason"}`; the decision 17 checks apply.
25. **A failed split is an `errors` row with type `model`** (agreed), its `link_id` → `about_me.id`. How a split error is told apart from a chat model error: see the next decision.
26. **Split errors use split codes only** (agreed): `bad_split` (a bad entry) and `split_failed` (any provider failure; the provider's code and body go in `message` and `detail`). Type `model` with code `bad_split` or `split_failed` means `link_id` → `about_me`; every other `model` row links to a message.
27. **`get_about_me_history()` returns versions oldest first** (agreed): `{"versions": [{"date": "<created_at, YYYY-MM-DD HH:MM:SS>", "text": "..."}]}`, the current version included, empty versions as `"text": ""`. A cut result still keeps the newest versions (3b decision 19).
28. **A saved entry links to the tool row** (agreed): `memories.message_id` and `memory_archive.replaced_by_message_id` point to the `remember` / `forget` tool row (one per call).
29. **No reason on a page delete** (agreed): `DELETE /api/memory/{id}` has no body; `archive_reason` stays empty.
30. **The Memory page does not poll** (agreed, keep it simple): it shows the split state as of when it loaded; reload to see a finished split.
31. **The Memory page look is provisional** (agreed), like the Chat page (3b decision 28): plain page, the builder's picks, a design pass later.
32. **`GET /api/memory` response** (agreed): all memory, no search; two separate parts. Dates in the decision 7 format; `about_me` is `null` before the first save; `split_status` `pending`/`done`/`failed`, `split_error` empty unless `failed`; an undated entry has `"date": null`, `"approx": false`; both lists sorted by key; no `count`.
   ```json
   {
     "about_me": {
       "id": 5,
       "text": "Goal: half marathon on 12 April, under 1:50. ...",
       "created_at": "2026-12-09 10:14:03",
       "split_status": "done",
       "split_error": "",
       "entries": [
         {
           "id": 11,
           "key": "goal",
           "text": "Half marathon on 12 April, under 1:50",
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
         "text": "Easy pace 6:00/km, app says 6:10",
         "reason": "HR falling at the same pace",
         "date": "2026-11-20 19:05:42",
         "approx": false
       }
     ]
   }
   ```
33. **`GET /api/memory/me/versions` response** (agreed): newest first.
   ```json
   {
     "versions": [
       {
         "id": 5,
         "text": "Goal: half marathon on 12 April, under 1:50. ...",
         "created_at": "2026-12-09 10:14:03"
       }
     ]
   }
   ```
34. **New chat prompt rules** (agreed), added to the 3b rules list; search rules wait for 3d:
   ```
   - Save facts about me and your coaching judgments with remember as soon as they come up. Don't ask first.
   - A coach note needs a reason: what in my data or my words led to it.
   - Keys name the topic, not the judgment (easy_target, not easy_too_fast). Reuse the existing key for the same topic; the new entry replaces the old.
   - Never save numbers you calculated or read from tools; read them again when needed.
   - Entries "About me (from my block)" are mine. If I say something that changes one, tell me to update my block on the Memory page.
   - If a key is under both headings with different values, tell me and ask which is right.
   - Use forget when an entry is no longer true, with the reason.
   ```
35. **Split call prompt** (agreed), the system message with `save_entries` forced; current entries listed as `- key: text`, block and chat together, sorted by key:
   ```
   Split my about-me text into memory entries and save them with save_entries.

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
   %s
   ```
36. **Tool descriptions** (agreed):
   - **`remember`** — "Saves an entry to memory. kind: fact (about me) or coach_note (your judgment). key: lowercase letters, digits and _, starting with a letter, max 40 characters; the same key replaces the entry. text: max 300 characters. reason: required for coach_note. date: when it became true, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD; default now. approx: true when you worked the date out; only with date."
   - **`forget`** — "Removes a chat entry from memory. reason is required. Entries from my about-me block can't be removed. Returns the removed text."
   - **`get_about_me_history`** — "Returns every version of my about-me block, oldest first, each with the local date it was saved (YYYY-MM-DD HH:MM:SS). The last one is current."
   - **`save_entries`** (split call only, never offered in chat) — "Saves the entries split from the about-me text. Each: key, text (max 300 characters), date (optional, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD), approx (only with date)."

## Tasks

### Task 1: Store — tables, about-me versions, entries and archive

**Files:**
- Create: `internal/store/migrations/00009_memory.sql`, `internal/store/aboutme.go`, `internal/store/memories.go`
- Test: `internal/store/aboutme_test.go`, `internal/store/memories_test.go`

**Interfaces:**
- Produces:
  ```go
  const (
  	SplitPending = "pending"
  	SplitDone    = "done"
  	SplitFailed  = "failed"
  	SourceBlock  = "block"
  	SourceChat   = "chat"
  	KindFact      = "fact"
  	KindCoachNote = "coach_note"
  )
  var ErrNotFailed = errors.New("the newest about-me version has not failed")

  type AboutMe struct {
  	ID          int64
  	Text        string
  	CreatedAt   time.Time
  	SplitStatus string
  	SplitError  string // errors.message, read with the row (LEFT JOIN); "" unless failed
  }
  type Memory struct {
  	ID                         int64
  	Key, Kind, Source          string
  	Text, Reason               string
  	AboutMeID, MessageID       int64  // 0 = NULL
  	Date                       string // local "YYYY-MM-DD HH:MM:SS"; "" = NULL
  	Approx                     bool
  }
  // MemoryChange is what one remember or forget call does.
  type MemoryChange struct {
  	Remember *Memory // remember: the new chat entry (MessageID is set by the store)
  	Forget   string  // forget: the key
  	Reason   string  // archive_reason of the archived row
  }
  type MemoryEdit struct {
  	Text, Reason, Date, ArchiveReason string
  	Approx                            bool
  }

  func (store *Store) AddAboutMe(ctx context.Context, text string, at time.Time) (AboutMe, error)
  func (store *Store) NewestAboutMe(ctx context.Context) (AboutMe, error) // ErrNotFound when none
  func (store *Store) AboutMeVersions(ctx context.Context) ([]AboutMe, error) // oldest first
  func (store *Store) WriteSplit(ctx context.Context, versionID int64, entries []Memory) (bool, error)
  func (store *Store) FailSplit(ctx context.Context, versionID int64, failure Error) (bool, error)
  func (store *Store) RetrySplit(ctx context.Context) error // ErrNotFailed
  func (store *Store) Memories(ctx context.Context) ([]Memory, error) // sorted by source, then key
  func (store *Store) AddMessageWithMemory(ctx context.Context, message Message, change MemoryChange) (Message, error)
  func (store *Store) EditMemory(ctx context.Context, id int64, edit MemoryEdit, at time.Time) error // ErrNotFound
  func (store *Store) DeleteMemory(ctx context.Context, id int64, at time.Time) error // ErrNotFound
  ```

Schema (00009), columns as the design's item 9 lists them:
- `about_me`: `id`, `text`, `created_at`, `split_status` (NOT NULL), `split_error_id` → `errors`.
- `memories`: `id`, `key`, `kind`, `source`, `text`, `reason` (NOT NULL DEFAULT ''), `about_me_id` → `about_me`, `message_id` → `messages`, `date` (TEXT, NULL when undated), `approx` (BOOLEAN NOT NULL DEFAULT FALSE); UNIQUE (`key`, `source`).
- `memory_archive`: its own `id` (3d's documents link to it), the `memories` columns except `id`, plus `archived_at`, `archived_by` (`model` or `me`), `archive_reason` (NOT NULL DEFAULT ''), `replaced_by_message_id` → `messages`. Only chat entries are archived: rebuilt block entries are deleted, not archived (design item 9: old block versions stay in `about_me`).

Behaviour:
- `AddAboutMe`: a non-empty text starts `pending`; an empty text starts `done` and deletes the block entries in the same transaction (decision 18).
- `WriteSplit` and `FailSplit` (one transaction each) do nothing and return false unless `versionID` is the newest version (decision 13, N7). `WriteSplit` replaces every `source = block` row with `entries` (kind `fact`, source `block`, `about_me_id` = versionID) and sets `done`, clearing `split_error_id`. `FailSplit` records `failure` (type `model`, `link_id` = versionID) and sets `failed` + `split_error_id`.
- `RetrySplit`: newest `failed` → `pending`; otherwise `ErrNotFailed`.
- `AddMessageWithMemory`: one transaction: append the message as `AddMessage` does, then apply the change. Remember: the current chat entry with the key (if any) moves to the archive (`archived_by = model`, `archive_reason` = change.Reason, `replaced_by_message_id` = the new row), and the new entry is written with `message_id` = the new row. Forget: the chat entry with the key moves to the archive the same way and is deleted; no entry → nothing changes.
- `EditMemory` / `DeleteMemory`: chat entries only (a block id or unknown id → `ErrNotFound`). The old row goes to the archive with `archived_by = me`, `replaced_by_message_id` NULL, `archive_reason` = edit.ArchiveReason (delete: ''). Edit updates text, reason, date, approx in place and empties `message_id` (N4).

- [ ] **Step 1: Write the failing tests**
  - `TestAddAboutMeStartsPending` (status `pending`, `NewestAboutMe` returns it, `SplitError` "").
  - `TestAddEmptyAboutMeClearsBlockEntries` (after a written split, `AddAboutMe(ctx, "", at)` → status `done`, no `source = block` rows).
  - `TestWriteSplitOnlyNewest` (versions 1 and 2; `WriteSplit(1, …)` → false, no rows; `WriteSplit(2, …)` → true, rows with `about_me_id` 2, kind `fact`; version 1 still `pending`).
  - `TestWriteSplitReplacesBlockEntriesOnly` (chat entry with key `goal` survives a block rebuild that also has `goal`).
  - `TestFailSplitRecordsError` (status `failed`; `SplitError` = the message; errors row type `model`, `link_id` = version id) and `TestFailSplitOnlyNewest`.
  - `TestRetrySplit` (failed → pending; pending → `ErrNotFailed`; no versions → `ErrNotFailed`).
  - `TestRememberArchivesReplaced` (second remember on `easy_target`: archive row has the first text, `archived_by` `model`, `archive_reason` = second reason, `replaced_by_message_id` = second tool row; the entry's `message_id` = second tool row).
  - `TestForgetArchivesAndDeletes`, `TestForgetUnknownKeyChangesNothing`.
  - `TestEditMemoryArchivesByMe` (archive `archived_by` `me`, `archive_reason` typed, `replaced_by_message_id` NULL; entry keeps its id, `message_id` 0) and `TestEditOrDeleteBlockEntryNotFound`.
  - `TestDeleteMemoryArchives`.
  - `TestMemoriesSortedBySourceThenKey`.
  - Add the new reads to `TestCorruptChatRowsAreReported`'s table in `chats_internal_test.go` if they scan rows the same way.
- [ ] **Step 2: Run** `go test ./internal/store/` — expected: FAIL (undefined).
- [ ] **Step 3: Implement** the migration and the methods above.
- [ ] **Step 4: Run** `go test ./internal/store/` — expected: PASS.
- [ ] **Step 5: Commit** `feat(store): about-me versions, memory entries and archive`.

### Task 2: Entry checks and the forced tool call

**Files:**
- Create: `internal/memory/check.go`; Test: `internal/memory/check_test.go`
- Modify: `internal/llm/client.go`; Test: `internal/llm/client_test.go`

**Interfaces:**
- Produces:
  ```go
  // package memory
  const (
  	MaxKeyChars  = 40
  	MaxTextChars = 300
  )
  // CheckEntry checks one entry (decision 17) and returns its date as stored:
  // "YYYY-MM-DD HH:MM:SS", a day-only date with 00:00:00, "" when none.
  func CheckEntry(key, text, date string, approx bool) (string, error)

  // package llm
  func (client *Client) ForceTool(ctx context.Context, messages []Message, tool Tool) (Reply, error)
  ```
- Check messages (the model and the page read them): `key "Ankle" must be lowercase letters, digits and _, starting with a letter`, `key is 41 characters, over 40`, `text is empty`, `text is 412 characters, over 300`, `date "12 March" must be YYYY-MM-DD HH:MM:SS or YYYY-MM-DD`, `approx needs a date`.

- [ ] **Step 1: Write the failing tests**
  - `TestCheckEntryValid` (table: `goal` / day-only date → `"2026-03-01 00:00:00"`; full date kept; no date → "").
  - `TestCheckEntryRejects` (table: each message above).
  - `TestCheckEntryCountsCharacters` (300 × "ă" passes; 301 fails; 40-character key passes, 41 fails).
  - `TestForceToolSendsToolChoice` (request body has `"tool_choice": {"type": "function", "function": {"name": "save_entries"}}` and the one tool; the reply's tool call is parsed as in `Chat`).
- [ ] **Step 2: Run** `go test ./internal/memory/ ./internal/llm/` — expected: FAIL.
- [ ] **Step 3: Implement.** `ForceTool` shares `Chat`'s timeout, error handling and parsing; only the request gains `tool_choice`.
- [ ] **Step 4: Run** the same — expected: PASS.
- [ ] **Step 5: Commit** `feat: memory entry checks; llm forced tool call`.

### Task 3: The split worker

**Files:**
- Create: `internal/memory/splitter.go`; Test: `internal/memory/splitter_test.go`

**Interfaces:**
- Consumes: Task 1 store methods; `CheckEntry`; `llm.Client.ForceTool`.
- Produces:
  ```go
  type Model interface {
  	ForceTool(ctx context.Context, messages []llm.Message, tool llm.Tool) (llm.Reply, error)
  }
  // NewSplitter: model nil = LLM not connected (splits wait).
  func NewSplitter(db *store.Store, model Model, location *time.Location, now func() time.Time) *Splitter
  func (splitter *Splitter) Connected() bool
  func (splitter *Splitter) Start()                                 // runs the loop; splits the newest version if pending
  func (splitter *Splitter) Save(ctx context.Context, text string) error // trims, AddAboutMe, wakes the loop
  func (splitter *Splitter) SplitAgain(ctx context.Context) error   // RetrySplit, wakes the loop
  func (splitter *Splitter) Shutdown()                              // cancels the running call, waits
  ```

Behaviour:
- One goroutine, woken by a 1-slot channel. On each wake, while the newest version is `pending` and the model is set: split it. A result for a version that is no longer newest is dropped by the store (decision 13); the loop then sees the newer `pending` version and splits it.
- The call: one system message, the decision 35 text with `now` (local, `YYYY-MM-DD HH:MM:SS`), the current entries as `- key: text` (block and chat, sorted by key; `(none)` when empty) and the block text; the `save_entries` tool with the decision 36 description and the JSON schema `{"entries": [{"key", "text", "date"?, "approx"?}]}` (`entries` required; each entry requires `key` and `text`).
- Results: a valid result → `WriteSplit`. Failures → `FailSplit` with codes `bad_split` / `split_failed` and messages as N7. A cancelled call (shutdown) records nothing; the version stays `pending`.

- [ ] **Step 1: Write the failing tests** (fake `Model`, real store in a temp file, `synctest`):
  - `TestSplitWritesEntries` (fake returns two entries → `memories` has them, status `done`; the request has `tool_choice` for `save_entries` and the block text and current entries in the system message).
  - `TestSaveWhileSplitRunsOnlyNewestWrites` (fake blocks on the first call; save v2; release → v1's entries dropped, v2 split, v1 still `pending`).
  - `TestShutdownMidSplitLeavesPending` (no errors row; a new splitter's `Start` splits it).
  - `TestSplitWithoutToolCallFails` (`bad_split`, "the model did not call save_entries"; old entries kept), `TestSplitBadArgumentsFails`, `TestSplitBadEntryFails` (`entry 2: text is 301 characters, over 300`), `TestSplitNoEntriesFails`.
  - `TestSplitProviderErrorFails` (`split_failed`, detail = provider body).
  - `TestSplitAgainRetries` (failed → split runs again, `done`).
  - `TestNotConnectedSaveStaysPending` (model nil: Save stores, no call, stays `pending`).
  - `TestSaveEmptyTextNoCall` (whitespace text → stored "", status `done`, no model call).
- [ ] **Step 2: Run** `go test ./internal/memory/` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./internal/memory/` — expected: PASS.
- [ ] **Step 5: Commit** `feat(memory): background split of the about-me block`.

### Task 4: Chat — memory tools, memory in the prompt

**Files:**
- Create: `internal/chat/tools_memory.go`; Test: `internal/chat/tools_memory_test.go`
- Modify: `internal/chat/tools.go`, `internal/chat/turn.go`, `internal/chat/service.go`, `internal/chat/prompt.go`, `cmd/vibe-training/main.go` (the `NewTools` call); Test: `internal/chat/prompt_test.go`, `internal/chat/turn_test.go`

**Interfaces:**
- Consumes: Task 1 (`Memories`, `AboutMeVersions`, `AddMessageWithMemory`, `MemoryChange`); `memory.CheckEntry`.
- Produces:
  ```go
  type ToolResult struct {
  	Content    string
  	ErrCode    string
  	ErrMessage string
  	Memory     *store.MemoryChange // set by a successful remember or forget
  }
  func NewTools(db *store.Store, location *time.Location, now func() time.Time) *Tools
  func systemPrompt(now time.Time, location *time.Location, fresh bool, typeList string, memories []store.Memory) string
  ```

Behaviour:
- Tools, with the decision 36 descriptions; `save_entries` is not offered in chat.
  - `remember(kind, key, text, reason?, date?, approx?)`: `kind` must be `fact` or `coach_note`; `CheckEntry`; a coach note without reason → `bad_arguments` "a coach_note needs a reason"; no date → now, local. Result decision 20; `Memory` = a remember change with `Reason` = the entry's reason.
  - `forget(key, reason)`: empty reason → `bad_arguments` "reason is required"; no chat entry with the key → `not_found`: "<key> is from your about-me block; only you can change it" when a block entry has it, else "no memory entry <key>" (decision 22). Result `{"removed": "<text>"}`; `Memory` = a forget change.
  - `get_about_me_history()`: `encodeList` with key `versions`, oldest first, `date` = `created_at` local (decision 27).
- `runTools` passes `result.Memory` to the save; `saveLocked(ctx, state, message, failure, change *store.MemoryChange)` uses `AddMessageWithMemory` when `change` is set (N1).
- `conversation` reads `Memories` each call and passes them to `systemPrompt`. The decision 34 rules are appended to the rules list (after the activity types line); then a blank line and the memory section exactly as decisions 8–10 and N8: `- key: text` for block entries; `- key (fact): text` / `- key (coach note): text` for chat entries, `. Reason: <reason>` when there is one; ` (since <date>)` or ` (since <date>, approx)` when dated.

- [ ] **Step 1: Write the failing tests**
  - `TestRememberSavesEntry` (new key → `{"saved": "easy_target"}`, change set), `TestRememberReplaced` (`"replaced"` holds the old text), `TestRememberDefaultDateIsNow`, `TestRememberCoachNoteNeedsReason`, `TestRememberBadKind`, `TestRememberBadEntry` (a `CheckEntry` message as `bad_arguments`).
  - `TestForgetRemoves`, `TestForgetBlockKey` (the block message), `TestForgetUnknownKey`, `TestForgetNeedsReason`.
  - `TestAboutMeHistoryOldestFirst` (two versions, local dates; an empty version as `"text": ""`).
  - `TestPromptMemorySection` (exact text for the decision 8 example entries), `TestPromptMemoryEmptyGroupsLeftOut` (no `Memory:` when there are none; only `From chats:` when only chat entries), `TestPromptMemoryRules` (the decision 34 lines present).
  - `TestTurnRememberWritesWithToolRow` (scripted model calls remember → entry's `message_id` = the tool row id; the next call's system prompt lists it).
  - `TestTurnTwoRemembersSameKey` (Review Focus 4).
- [ ] **Step 2: Run** `go test ./internal/chat/` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./internal/chat/` — expected: PASS.
- [ ] **Step 5: Commit** `feat(chat): remember, forget, about-me history; memory in the prompt`.

### Task 5: Server routes and wiring

**Files:**
- Create: `internal/server/memory.go`; Test: `internal/server/memory_test.go`
- Modify: `internal/server/server.go` (routes; `New` gains a `MemoryService`), `cmd/vibe-training/main.go`

**Interfaces:**
- Consumes: `memory.Splitter`, Task 1 store reads and page changes, `memory.CheckEntry`.
- Produces: routes as decisions 32, 33 and N5:
  - `GET /api/memory`, `GET /api/memory/me/versions` (newest first), `PUT /api/memory/me`, `POST /api/memory/me/split`, `PUT /api/memory/{id}`, `DELETE /api/memory/{id}`.
  - `type MemoryService interface` over the splitter and the store calls these routes use; `*LiveMemory` is the real one (same pattern as `LiveChats`).

Behaviour:
- Times out as local `YYYY-MM-DD HH:MM:SS` in `cfg.Location`; `"date": null` for undated entries.
- `PUT /api/memory/{id}`: the entry must be a chat entry (404 otherwise); `CheckEntry`; a coach note needs a reason (400 "a coach_note needs a reason").
- main: one `llm.Client` serves chat and split; `NewSplitter(db, model, cfg.Location, time.Now)` (nil model without a key), `Start()` after the store opens; `Shutdown()` deferred next to `chats.Shutdown()`, so it runs before the worker and the database close.

- [ ] **Step 1: Write the failing tests**
  - `TestGetMemory` (exact decision 32 JSON for one block and one chat entry; `"about_me": null` before a save).
  - `TestGetVersionsNewestFirst`.
  - `TestPutAboutMe` (204; version stored; trimmed), `TestPutAboutMeTooLarge` (413 over 16 KB).
  - `TestSplitAgain` (204 when failed; 409 otherwise).
  - `TestPutMemory` (204; archived), `TestPutMemoryBadEntry` (400 with the check message), `TestPutMemoryBlockEntry` (404), `TestDeleteMemory` (204; 404 for a block entry).
  - `TestMemoryRoutesNeedLogin` (401 without a session).
- [ ] **Step 2: Run** `go test ./internal/server/ ./cmd/...` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./...` — expected: PASS.
- [ ] **Step 5: Commit** `feat(server): memory routes`.

### Task 6: Memory page and chat action lines

**Files:**
- Create: `web/src/api/memory.ts` (+ test), `web/src/features/memory/MemoryPage.tsx` (+ test), smaller components there as needed
- Modify: `web/src/features/home/Home.tsx` (Memory button), `web/src/Session.tsx` (page `"memory"`), `web/src/features/chat/rowText.ts` (+ test)

**Interfaces:**
- Consumes: the Task 5 routes; `GET /api/chats/status` for `llm_connected` (N6).

Behaviour (design item 12, decisions 21, 23, 30, 31):
- The block: text box with the newest text, Save (`PUT /api/memory/me`, then refetch). Under it the split state: `pending` → "Splitting…" with a key, "not split yet: LLM not connected" without; `failed` → "split failed: <message>" and, with a key, **Split again**. No polling: the state is as of the last load.
- Block entries, read-only: key, text, date (and "approx").
- Chat entries: key, kind, text, reason, date (and "approx"), **Edit** (text, reason, date, approx, archive reason; a 400's message is shown) and **Delete**.
- The entry count (both lists), and past block versions, newest first, with dates.
- Chat action lines: `remember` → `Saved <key>: <text>`; `forget` → `Forgot <key>: <reason>`.

- [ ] **Step 1: Write the failing tests**
  - api: each call's method, path and body; type guards reject a wrong shape.
  - page: shows the block and its entries; each split-state text; Split again only when failed and connected; Save sends the text; Edit sends the decision 24 body and shows a 400 message; Delete calls the route; the count; versions newest first.
  - `actionLine("remember", …)` → `Saved easy_target: Easy pace 6:00/km`; `actionLine("forget", …)` → `Forgot easy_target: changed plan`.
  - Home has a Memory button that opens the page.
- [ ] **Step 2: Run** `cd web && npm test` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make test && make lint` — expected: PASS.
- [ ] **Step 5: Commit** `feat(web): memory page; save and forget action lines`.

### Task 7: README

**Files:**
- Modify: `README.md`

- [ ] **Step 1:** Add a Memory section: write the about-me block, check the split, Split again on failure, edit or delete chat entries; without `LLM_API_KEY` the block is saved and split at the first start with a key.
- [ ] **Step 2:** Privacy: the about-me text and every memory entry go to the provider (entries in every chat call, the block in each split call).
- [ ] **Step 3: Run** `make lint` — expected: PASS.
- [ ] **Step 4: Commit** `docs: memory page and privacy`.
