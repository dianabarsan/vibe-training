# Stage 3b: Chat with Data Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** I can open a chat, ask about my Garmin data, and the model answers by reading it through tools, with every step saved and shown live.

**Architecture:** A new `internal/llm` package talks to an OpenAI-compatible chat API. A new `internal/chat` package runs turns (model call → tools → model call, max 8 rounds), saves every row to `messages`, waits for a running sync, and pushes saved rows to listeners. `internal/server` adds the chat routes and a server-sent-events stream; the web app adds a bare Chat page.

**Tech Stack:** Go 1.27 stdlib (`net/http`, `encoding/json`), SQLite + goose, React 19 + TanStack Query, `react-markdown` + `remark-gfm`.

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md` (approved). Stage 3 is three plans: 3a sync and errors (done), **3b chat with data (this plan)**, 3c memory and past search.

## Decided with Diana while planning

1. **Scope of 3b** (agreed): the LLM client (chat calls only); tables `chats` and `messages`, and `activities.parent_type_id` / `parent_type_key`; the chat loop (round cap 8, input checks, a message sent mid-turn joins the turn, a turn outlives the connection); the 6 data tools; streaming; waiting for the sync (Syncing / throttled / failed, the "Stop sync and use old data" button, the `new_chat` trigger, `sync_id` + `data_fresh` on every row); the system prompt without memory; "LLM not connected" without a key; the Chat page; the README privacy section. **3c** gets embeddings and `documents` (and re-embedding), `about_me`, `memories`, `memory_archive`, the block split, `remember`, `forget`, `search_past`, `get_chat`, `get_about_me_history`, memory in the prompt, and the Memory page. After 3b the model remembers nothing between chats.

2. **Markdown library** (agreed): `react-markdown` + `remark-gfm` (tables). Safe by default: raw HTML is not rendered.
3. **What the Chat page receives** (agreed, for now): raw `messages` rows without tool results; the page builds the action lines itself. Can change later (e.g. server-built display items, which 3c's `get_chat` would also use).
4. **Row fields sent to the page** (agreed): `id`, `seq`, `turn`, `role`, `created_at`; `content` for user and assistant rows only (never tool results); `tool_name` and `tool_args` on tool rows; `is_error` plus the error's one-line `message` from `errors`; `data_fresh`. Left out: `round`, `tool_calls`, `tool_call_id`, `model`, `tokens_in/out`, `duration_ms`, `sync_id`, `chat_id`.
5. **In-between text** (agreed): text the model writes alongside tool calls is shown on the page as a small grey line among the action lines.
6. **Chat list and new chats** (agreed): `GET /api/chats` → `[{id, title, started_at, last_message_at}]`, newest first, all chats, no paging. **A chat is created only when its first message is sent**; New chat only opens a blank page, so there are no empty chats.
7. **New chat starts a sync from the client** (agreed): pressing New chat sends `POST /api/data/sync {"trigger": "new_chat"}`, so `new_chat` joins the triggers the page may send (`app_open`, `timer`, `refresh`, `new_chat`); the page restarts its 15-minute timer as for any sync it starts.
8. **Message checks** (agreed): text is required; empty or whitespace-only → `400`; over 8,000 characters → `400`.
9. **Sending messages** (agreed): first message → `POST /api/chats {"text"}` creates the chat (title = first ~60 characters) with the message as its first row and starts the turn; returns `{id, title, started_at, last_message_at}`; the page then opens `GET /api/chats/{id}/stream`. Later messages → `POST /api/chats/{id}/messages {"text"}` → `202` at once, joining the running turn if there is one; unknown chat → `404`.
10. **Opening a chat and the stream** (agreed): `GET /api/chats/{id}` → `{id, title, started_at, last_message_at, rows, turn_running}`. `GET /api/chats/{id}/stream` (SSE) sends `row` (a saved row, event id = `seq`), `turn` (`{running}` when a turn starts or ends) (the `waiting` event was dropped by decision 23). Reconnect: `EventSource` resends the last event id and the server sends only rows after that `seq`; on first open the page passes the last `seq` from the GET. A failed sync has no event; its rows show `data_fresh = false`.
11. **Tool shapes** (agreed): dates `"YYYY-MM-DD"` (local days); `from` and `to` inclusive and required (no default range); `type` an optional Garmin type key; `id` a number; `full` a boolean, off by default. Field names ours, short `snake_case`, unit in the name where it helps (`distance_km`, `avg_hr`, `pace_min_km`); the full list per tool is in this plan (checked). Results are one JSON object per tool (`{"activities": [...]}`, `{"nights": [...]}`); an empty range is an empty list. Errors go back as `{"error": "readable text"}`, with `is_error` on the row and an `errors` row (`bad_range`, `not_found`, `truncated`); a truncated result also carries `"note": "result cut; narrow the range"`.
12. **3b system prompt covers** (agreed, first try, refined later): role (running and strength coach, short answers); today's full date, weekday, time and time zone; units (km, min/km, kg); read numbers through tools and never guess them; pick the narrowest date range; report a calculation that disagrees with the app; say when data may be missing. Memory, saving, past search and about-me parts come in 3c. The full text is in this plan (checked).
13. **Sync state for the model** (agreed): one prompt line, `data: fresh` or `data: stale`, set for each model call from the same value as that row's `data_fresh` (fresh = the last sync finished; stale = stopped, failed or still running).
14. **Starting model class** (agreed): a small flash/mini model from a big lab, set by `LLM_MODEL`; evals in stage 4 pick the real default.
15. **Starting model** (agreed): `google/gemini-3.8-flash` on OpenRouter ($0.83 in / $4.13 out per 1M tokens, checked 2026-12-08; estimate $5–9 a month at one chat a day of ~10 turns with full replay). Evals check cost and quality.
16. **`activities.type_id`** (agreed): a new column with Garmin's own type id, filled from raw for existing rows and by the sync from then on, so the parent's key is found with plain SQL (`SELECT type_key FROM activities WHERE type_id = ?`).
17. **Split elevation gain** (agreed): `splits` gains `elev_gain_m` (nullable), filled by the sync from the library's `Split.ElevationGain` from then on. Splits already stored are **not** fetched again: their `elev_gain_m` stays empty and the tool leaves the field out for them.
18. **Field mapping details** (agreed): activity `end` = `endTimeGMT` shown in the same UTC offset as the start; run/walk = only Garmin's `RWD_RUN`/`RWD_WALK`/`RWD_STAND` parts, as `run`, `walk`, `stand`; daily stress shares as whole percentages (Garmin's fraction × 100); `body_battery_feedback` = `endOfDayDynamicFeedbackEvent.feedbackLongType`; `cycling_vo2max` from `cycling.vo2MaxPreciseValue`; default rule: nulls dropped, speeds → pace `<key>_min_km` (`maxVerticalSpeed` stays m/s), durations, `hrTimeInZone_*` and `fastestSplit_*` → `h:mm:ss`, `*InMeters` → `<base>_m`, `summarizedExerciseSets` (ms) use the strength exercise mapping. Tool error codes: `bad_range`, `not_found`, `truncated`, `unknown_tool`, `bad_arguments`.
19. **Tool details from the build** (agreed): error code `read_failed` when stored data can't be read (the model sees "reading the stored data failed"; the cause is logged); a result over the limit keeps the newest whole items; a last split shorter than 1 km carries `distance_km` and `partial: true`; swim pool length goes out as `pool_length_m` (Garmin's cm ÷ 100); the default rule drops Garmin's `activity_type` object (`type` says it) and keeps `split_summaries`.
20. **Start and end for every type** (agreed): the default rule sends `start` (and `end`) as `YYYY-MM-DD HH:MM`, the same names and format as runs, strength and the list, instead of Garmin's `start_time_local`.
21. **Times in Garmin's format** (agreed; replaces the `HH:MM` part of 20 and of the unit line in the field lists): times go out as `YYYY-MM-DD HH:MM:SS`, Garmin's own format. An activity's `start` is Garmin's `startTimeLocal` value unchanged; values we must build (activity `end`, sleep times from timestamps) use the same format. Our names (`start`, `end`, …) stay.
22. **Durations as `h:mm:ss` everywhere** (agreed; replaces sleep `h:mm` in the field lists): every duration, sleep included, goes out as `h:mm:ss`; no seconds are cut.
23. **The page blocks Send while a sync runs** (agreed; replaces N7 and the `waiting` event): the chat page polls `GET /api/data/status`; while the state is `syncing` or `throttled`, Send is disabled and the page shows "Syncing…" (or the throttle retry time) with a Stop button (`POST /api/data/sync/stop`). The server never holds a turn for a sync and has no `waiting` event. The turn still reads the worker status for the `data: fresh|stale` prompt line and the rows' `data_fresh` / `sync_id`. A sync that starts between the page's last check and Send is not waited for.
24. **Turn behaviour from the Task 5 build** (agreed): (a) `round_cap` is recorded after round 8 whether the model then answers or not. It gets one more call with the system message "You have used the 8 tool rounds this turn allows. Answer now with what you have." (not saved as a row); tools are still sent; the extra call's row is saved with `round = 9`. If it calls tools anyway they run and the turn ends with no reply; the error is linked to the round-8 assistant row. (b) On open the stream sends the stored rows after `seq`, then the current `turn {running}`, then live events. (c) `turn` events go out only when "running" changes; a turn chained from a mid-turn message sends none. N4 stays (sending mid-turn is allowed).
25. **Error messages and database failures** (agreed): an error row's one-line message is read together with the rows (`LEFT JOIN errors` on `messages.error_id`, standard SQL) into a new `store.Message.ErrorMessage` field, and set on save so live rows carry it; no per-row lookup. No recovery code for database failures: they are not retried. A stream that hits one ends with an error the browser logs to its console; no special handling for unlikely cases.
26. **Body limit stays 16 KB** (agreed): messages are normal English, so 8,000 characters fit; text with many multi-byte characters may be refused before the 8,000-character check, and that is accepted.
27. **Thinking line** (agreed): while a turn runs (from `turn_running` and `turn` events) the page shows a grey "Thinking…" line under the last row; it goes away when the turn ends. No stop-turn button.
28. **Chat page look is provisional** (agreed): no hard UI rules now; the UI will likely change. The Task 7 builder's picks are used for navigation, list entries, the stale mark, error rows, send failures and small texts. In-between text is told apart on the page (grey when a tool row of the same turn follows it), within decisions 3–5; no server change.
29. **Empty model reply** (agreed): a reply with no text and no tool calls is saved as an error row (`is_error`, `errors` type `model`, code `empty_reply`, message "The model sent an empty reply") and, like other failed assistant rows, left out of later calls. Tool error results are kept: every tool call stays answered, so N5 does not replace them with `interrupted`.
30. **Parent type key stays as is** (agreed): `parent_type_key` is filled from a stored activity of the parent type. A child type (`treadmill_running`) gets run handling only once a plain activity of its parent type is stored; no types table and no fixed list.
31. **Page order stays by `seq`** (agreed): a message sent mid-turn shows where it was saved, so the old turn's later rows can show under it. No ordering by turn.
32. **`finish_reason` is not read** (agreed): a reply cut off by the model's output limit (`length`) or a safety filter (`content_filter`) is saved as a normal reply. A blocked reply with no text is already `empty_reply` (decision 29).

## Picked with Diana while reading the plan (N1–N11)

- **N1. Packages — agreed.** `internal/llm` (provider client), `internal/chat` (turns, tools, prompt, listeners), with tools in `internal/chat/tools*.go`.
- **N2. LLM settings — agreed.** `LLM_BASE_URL` (default `https://openrouter.ai/api/v1`), `LLM_API_KEY` (secret, empty = not connected), `LLM_MODEL` (default `google/gemini-3.8-flash`). `EMBEDDING_MODEL` waits for 3c.
- **N3. Provider timeout — agreed: 120 s.** One model call may take at most 120 s; then it fails like any provider error (assistant row with `is_error`, `errors` row `type = model`, code `timeout`). No retry (design item 6).
- **N4. A message sent while a model call is in flight — agreed: let it finish.** The call is not cancelled: its reply or tool calls are saved and its tools run, then the old turn ends and the new turn starts with the new message. If the call returned a final reply, that reply ends the old turn normally.
- **N5. Rows left without a tool result — agreed: fill on replay.** (server stopped between an assistant row with tool calls and its tool rows). When a chat is replayed to the provider, each missing tool result is filled with `{"error": "interrupted"}` (not saved), because the provider rejects unanswered tool calls.
- **N6. Shutdown during a turn — agreed.** On SIGTERM running turns get the shutdown context: the in-flight model call is cancelled and the turn stops; rows saved so far stay. No `errors` row.
- **N7. Waiting for the sync — replaced by decision 23 (the page blocks Send).** Was: When a turn starts, if the worker state is `syncing` or `throttled`, the turn waits (sending `waiting` events) until the state changes; Stop sync ends the wait. A message never starts a sync itself (syncs come from app open, New chat, timer, Refresh).
- **N8. Without `LLM_API_KEY` — agreed.** `POST /api/chats` and `POST …/messages` answer `503` `{"error": "LLM not connected: set LLM_API_KEY"}`; `GET /api/chats/status` → `{"llm_connected": bool}` lets the page show the notice before typing. Chat list and old chats still open.
- **N9. The sync status in the header — agreed: not in 3b.** The chat shows its own waiting line and Stop button only; the header status stays a Todo.
- **N11. The activity name — agreed: sent everywhere.** `activityName` (e.g. "Timisoara Running", "Strength") goes out as `name` in `list_activities` and in `get_activity` for every type. My person name (`owner*`) never goes.
- **N10. Event hub — agreed.** One in-memory listener list per chat; a saved row is pushed to every open stream of that chat. A slow listener has a buffer of 64 events; when full it is dropped and its stream closes (the browser reconnects and catches up from its last `seq`).

## Global Constraints

- Ports: app 47813, Vite 47814. Never 8080.
- Standard SQL only (works on Postgres too): no JSON functions, `||` and `CAST` only; JSON is read in Go.
- Follow `docs/guidelines/go.md` (descriptive names, never single letters except `t`; `log/slog`; tests short) and `docs/guidelines/react.md`; coverage gates stay (Go ≥ 95% per package, web ≥ 95%).
- `LLM_API_KEY` and `GARMIN_API_KEY` never reach logs, responses or the browser.
- My name (`ownerFullName`, `ownerDisplayName`, `ownerProfileImageUrl*`) and GPS (`startLatitude`, `startLongitude`, `endLatitude`, `endLongitude`, any `*Latitude`/`*Longitude`) never go to the LLM, shallow or full.
- Every row is saved as it happens; nothing is rolled back; no automatic retry of a model call.
- Round cap 8 per turn; after round 8 the app tells the model to answer with what it has and records an `errors` row code `round_cap`.
- Tool input checks: date range at most 366 days, `from ≤ to`, results at most 20,000 characters (cut, with `note`), unknown id → `not_found`.
- Every new route sits behind login, inside the cross-origin protection like the others.
- Message text: required, not only whitespace, at most 8,000 characters.
- `data` prompt line: `data: fresh` or `data: stale`, from the same value as the row's `data_fresh`.

## Review Focus

1. **A message sent mid-turn** must appear after the current round's tool results and start a new turn number; the provider must never see a user message between a tool call and its result. Test in Task 5.
2. **A chat replayed after a crash** with an unanswered tool call must still be accepted by the provider (N5 fill). Test in Task 5.
3. **Two streams open on one chat** (two tabs) both get every row, and a reconnect with `Last-Event-ID` gets only later rows, none twice. Test in Task 6.
4. **A Garmin record with missing fields** (an old activity without `locationName`, a sleep night without scores) gives a result without those fields, never a crash or `null` soup. Test in Task 4.
5. **A tool result over 20,000 characters** (a year of `list_activities`) is cut, still valid JSON, and carries the `note`. Test in Task 4.

---

## Tool field lists (checked by Diana)

Names are ours (decided: short `snake_case`, unit in the name where it helps). Units converted: pace `m:ss` per km, durations `h:mm:ss` (sleep included), distance km with 2 decimals, times local `YYYY-MM-DD HH:MM:SS`. A field missing in Garmin's JSON is left out of the result.

**`list_activities(from, to, type?)`** → `{"activities": [...]}`, oldest first:
`id`, `start`, `type`, `name` (activity name), `distance_km`, `duration`, `avg_hr`, `pace_min_km` (runs), `training_load`, `aerobic_te`, `place`.

**`get_activity(id, full?)` — runs (`running` and its children)** → `{"activity": {...}}`:
- when and what: `id`, `start`, `end`, `type`, `name`, `place`
- distance and time: `distance_km`, `duration`, `moving_time`, `elapsed_time`
- pace: `pace_min_km`, `gap_min_km` (grade-adjusted), `max_speed_min_km`
- HR: `avg_hr`, `max_hr`, `hr_zone_1`…`hr_zone_5` (time `h:mm:ss`)
- effect: `aerobic_te`, `anaerobic_te`, `te_label`, `training_load`, `aerobic_te_message`, `anaerobic_te_message`
- form: `cadence_avg`, `cadence_max`, `stride_m`, `ground_contact_ms`, `vertical_oscillation_cm`, `vertical_ratio`
- power: `power_avg`, `power_max`, `power_norm`, `power_zone_1`…`power_zone_5`
- fastest: `fastest_1k`, `fastest_mile`, `fastest_5k`
- elevation: `elev_gain_m`, `elev_loss_m`, `elev_min_m`, `elev_max_m`
- body: `calories`, `body_battery_change`, `resp_avg`, `resp_min`, `resp_max`, `intensity_min_moderate`, `intensity_min_vigorous`
- other: `temp_min_c`, `temp_max_c`, `lap_count`, `run_walk` (from `splitSummaries`: per kind `count`, `distance_km`, `duration`, `pace_min_km`)
- `full: true` adds `splits`: per km `km`, `duration`, `pace_min_km`, `avg_hr`, `elev_gain_m` (from the `splits` table).

**`get_activity` — strength (`strength_training`)**: `id`, `start`, `end`, `type`, `name`, `duration`, `avg_hr`, `max_hr`, `hr_zone_1`…`5`, `exercises` (per exercise: `category`, `sub_category`, `sets`, `reps`, `max_weight_kg`, `volume_kg`, `duration`), `total_sets`, `total_reps`, `aerobic_te`, `anaerobic_te`, `te_label`, `training_load`, `aerobic_te_message`, `anaerobic_te_message`, `calories`, `body_battery_change`. Full = shallow.

**`get_activity` — every other type (default rule)**: every field of Garmin's JSON except my person name, GPS, junk and bookkeeping (`activityName` stays, as `name`), with Garmin's own key names converted to `snake_case` and units converted where the key says the unit (`distance`, `duration`, speeds, `*InMeters`). Bookkeeping dropped: `owner*`, `privacy`, `eventType`, `activityUUID`, `beginTimestamp`, `startTimeGMT`, `endTimeGMT`, `sportTypeId`, `manufacturer`, `isFavorite`/`favorite`, `hasImages`, `hasVideo`, `isParent`/`parent`, `autoCalcCalories`/`isAutoCalcCalories`, `elevationCorrected`/`isElevationCorrected`, `decoDive`/`isDecoDive`, `summarizedDiveInfo`, `qualifyingDive`, `manualActivity`/`isManualActivity`, `pr`/`isPR`, `waterEstimated`, `packWeightCalories`, `minActivityLapDuration`, `userProfileId`, `deviceId`, `timeZoneId`. Junk: `avgElevation` when -500, empty lists. `activityId` stays as `id`.

**`get_sleep(from, to, full?)`** → `{"nights": [...]}`: `date`, `start`, `end`, `sleep` (h:mm:ss), `nap` (h:mm:ss), `score`, `score_label` (qualifier), `avg_hr`, `spo2_avg`, `spo2_low`, `resp_avg`, `resp_low`, `resp_high`, `avg_stress`, `feedback`, `insight`, `personal_insight`. Full: the stored JSON minus bookkeeping (`userProfilePK`, `id`, ids, device ids); keeps `sleepLevels` (the stage timeline) and drops the per-minute series lists.

**`get_daily(from, to, full?)`** → `{"days": [...]}`: `date`, `steps`, `floors_up`, `floors_down`, `calories_total`, `calories_active`, `calories_resting`, `hr_resting`, `hr_min`, `hr_max`, `intensity_min_moderate`, `intensity_min_vigorous`, `resp_avg`, `resp_min`, `resp_max`, `stress_avg`, `stress_max`, `stress_label`, `stress_share` (`rest`, `low`, `medium`, `high`, `activity`, as percentages), `body_battery_min`, `body_battery_max`, `body_battery_charged`, `body_battery_drained`, `body_battery_latest`, `body_battery_feedback` (end-of-day feedback type). Full: stored JSON minus bookkeeping.

**`get_hrv(from, to, full?)`** → `{"days": [...]}`: `date`, `last_night_avg`, `weekly_avg`, `last_night_5min_high`, `baseline_low_upper`, `baseline_balanced_low`, `baseline_balanced_upper`, `status`, `feedback`. Full = shallow (nothing else is kept but bookkeeping).

**`get_vo2max(from, to, full?)`** → `{"days": [...]}`: `date`, `vo2max` (precise value), `sport`, `sub_sport`, `cycling_vo2max` (if any). Full = shallow.

## System prompt text (checked by Diana; first try, refined later)

```
You are a running and strength coach for one person. Answer briefly and plainly.

Today: {Weekday}, {YYYY-MM-DD}, {HH:MM} ({time zone}).
Units: km, min/km, kg.
data: {fresh|stale}

Rules:
- Read every number about my training, sleep and health through the tools. Never guess or invent one.
- Ask the tools for the narrowest date range that answers the question.
- If your own calculation disagrees with a number the app gives, say so plainly: it means a fault somewhere.
- When data is stale or a tool says something is missing, say that the newest data may be missing.
- Activity types: use these keys for list_activities' type filter: {types with counts}.
```

The types line is the `list_activities` description addition the design asks for; it is also in that tool's description.

---

### Task 1: Store — chats, messages, activity parent type

**Files:**
- Create: `internal/store/migrations/00006_chats.sql`, `internal/store/chats.go`, `internal/store/chats_test.go`
- Modify: `internal/store/activities.go` (`Activity` gains `TypeID`, `ParentTypeID int64` and `ParentTypeKey string`; written by `writeActivity`), `internal/store/activities_test.go`

**Interfaces:**
- Produces:
  - `type Chat struct { ID int64; Title string; StartedAt, LastMessageAt time.Time }`
  - `type Message struct { ID, ChatID int64; Seq, Turn, Round int; Role, Content, ToolCalls, ToolCallID, ToolName, ToolArgs, Model string; ErrorMessage string; TokensIn, TokensOut, DurationMS int; IsError bool; ErrorID, SyncID int64; DataFresh bool; CreatedAt time.Time }` — `ErrorMessage` is the `errors.message` read with the rows (decision 25).
  - `func (store *Store) CreateChat(ctx, title string, first Message) (Chat, Message, error)` — one transaction; `first.Seq = 1`, `Turn = 1`.
  - `func (store *Store) AddMessage(ctx, message Message) (Message, error)` — sets `Seq` = last + 1 for the chat, updates `chats.last_message_at`.
  - `func (store *Store) Chats(ctx) ([]Chat, error)` — newest `last_message_at` first.
  - `func (store *Store) Chat(ctx, id int64) (Chat, error)` — `ErrNotFound` for an unknown id.
  - `func (store *Store) Messages(ctx, chatID int64, afterSeq int) ([]Message, error)` — ordered by `seq`.
  - `func (store *Store) ActivityTypes(ctx) ([]TypeCount, error)` — `type TypeCount struct { Key, ParentKey string; Count int }`, most used first.
  - `func (store *Store) ActivitiesBetween(ctx, fromDay, toDay, typeKey string) ([]Activity, error)` — `typeKey` empty = all; else `type_key = ? OR parent_type_key = ?`; oldest first.
  - `func (store *Store) Activity(ctx, id int64) (Activity, error)`, `func (store *Store) HealthDays(ctx, kind, fromDay, toDay string) ([]HealthDay, error)` — `type HealthDay struct { Day string; Raw json.RawMessage }`.
  - `var ErrNotFound = errors.New("not found")` (reuse if one exists).

- [ ] **Step 1: Write failing tests** in `chats_test.go`: `TestCreateChatSavesFirstMessage` (seq 1, turn 1, `Chats` returns it), `TestAddMessageNumbersSeq` (seq 2, 3; `last_message_at` moves), `TestMessagesAfterSeq` (afterSeq 1 → rows 2..n), `TestChatUnknown` (`ErrNotFound`), `TestActivitiesBetweenParentKey` (`running` returns running + trail_running + treadmill_running; `trail_running` returns only itself), `TestActivityTypesCounts`; in `activities_test.go` `TestUpsertKeepsParentType`. In the migration test file: `TestMigrationFillsParentType` — rows inserted at version 5 with raw `activityType.parentTypeId` get `parent_type_id`, and `parent_type_key` when an activity with that `typeId` exists (running typeId 1 → trail's parent key `running`); none → key empty.
- [ ] **Step 2:** `go test ./internal/store/` → FAIL (undefined).
- [ ] **Step 3:** Migration `00006_chats.sql`: tables `chats` (`id`, `title`, `started_at`, `last_message_at`) and `messages` (columns as `Message`, `chat_id` → `chats`, unique `(chat_id, seq)`, index on `(chat_id, seq)`), `activities` gains `type_id INTEGER`, `parent_type_id INTEGER` and `parent_type_key TEXT`. Backfill in a separate goose **Go** migration `00007_activity_types.go` (a goose version is SQL or Go, not both), because standard SQL can't read JSON: read every activity's raw `activityType.typeId` / `parentTypeId`, set `type_id` and `parent_type_id`, then `parent_type_key = (SELECT type_key FROM activities WHERE type_id = parent_type_id LIMIT 1)`. Down drops the tables and columns.
- [ ] **Step 4:** Implement the functions; `go test ./internal/store/` → PASS.
- [ ] **Step 5:** `make lint`; commit `feat(store): chats and messages tables; activity parent type`.

### Task 2: Sync fills the parent type; `new_chat` trigger

**Files:**
- Modify: `internal/garminsync/convert.go` (`toActivity` fills `TypeID` and `ParentTypeID` from `activityType`; the store's `writeActivity` fills `parent_type_key` with `SELECT type_key FROM activities WHERE type_id = ?`, and when a new type id arrives it fills `parent_type_key` on existing rows whose `parent_type_id` equals it), `internal/garminsync/worker.go` (`TriggerNewChat = "new_chat"`), `internal/server/data.go` (`clientTriggers` gains `new_chat`), their tests.

**Interfaces:**
- Consumes: `store.Activity.ParentTypeID/ParentTypeKey` (Task 1).
- Produces: `garminsync.TriggerNewChat`; `Worker.Status()` unchanged (Task 5 reads `State` and `RetryAt`, and the last sync's outcome — add `Status.LastSyncDone bool` and `Status.LastSyncID int64`).

- [ ] **Step 1: Failing tests:** `TestSyncFillsParentType` (a trail run synced after a road run gets `parent_type_key = "running"`; a first `indoor_rowing` with no parent seen gets `parent_type_id` only); `TestDataSyncAcceptsNewChat` (204, `Sync("new_chat")`); `TestStatusReportsLastSync` (`LastSyncID` = the last `syncs.id`, `LastSyncDone` true only for outcome `done`).
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** implement; when an activity of a parent type arrives later, fill `parent_type_key` on existing rows with that `parent_type_id` (store `func (store *Store) FillParentTypeKey(ctx, typeID int64, key string) error`).
- [ ] **Step 4:** `go test ./internal/garminsync/ ./internal/server/ ./internal/store/` → PASS.
- [ ] **Step 5:** commit `feat: sync fills activity parent type; new_chat trigger`.

### Task 3: LLM client and settings

**Files:**
- Create: `internal/llm/client.go`, `internal/llm/client_test.go`
- Modify: `internal/config/config.go` (+ test): `LLMBaseURL`, `LLMAPIKey`, `LLMModel` (N2).

**Interfaces:**
- Produces:
  - `type Message struct { Role, Content string; ToolCalls []ToolCall; ToolCallID string }`, `type ToolCall struct { ID, Name, Arguments string }` (arguments raw JSON text), `type Tool struct { Name, Description string; Parameters json.RawMessage }`
  - `type Reply struct { Content string; ToolCalls []ToolCall; Model string; TokensIn, TokensOut int }`
  - `type Client struct{...}`; `func New(baseURL, apiKey, model string, httpClient *http.Client) *Client`; `func (client *Client) Chat(ctx context.Context, messages []Message, tools []Tool) (Reply, error)`
  - `type ProviderError struct { Status int; Code, Message, Body string }` (Body = raw response, for `errors.detail`).

- [ ] **Step 1: Failing tests** (`httptest.Server`): `TestChatSendsModelToolsAndKey` (POST `{baseURL}/chat/completions`, `Authorization: Bearer key`, body has `model`, `messages`, `tools` with `type: "function"`); `TestChatParsesToolCalls`; `TestChatParsesReplyAndUsage`; `TestChatProviderError` (HTTP 400 JSON error → `*ProviderError` with status, code, message, body); `TestChatTimeout` (120 s via ctx, N3; test with a short ctx); `TestChatKeyNeverInError` (error text has no key); `TestLoadLLMDefaults` (config defaults per N2; empty key allowed).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement with `net/http` + `encoding/json` only. **Step 4:** PASS.
- [ ] **Step 5:** commit `feat(llm): OpenAI-compatible chat client; LLM settings`.

### Task 4: Data tools

**Files:**
- Create: `internal/chat/tools.go` (registry, checks, cut), `internal/chat/tools_activities.go`, `internal/chat/tools_health.go`, `internal/chat/units.go`, tests next to each.

**Interfaces:**
- Consumes: Task 1 store reads.
- Produces:
  - `type ToolResult struct { Content string; ErrCode, ErrMessage string }` (Content = JSON text sent to the model; ErrCode empty on success).
  - `type Tools struct{...}`; `func NewTools(store *store.Store, location *time.Location) *Tools`
  - `func (tools *Tools) Definitions(ctx) ([]llm.Tool, error)` — 6 tools; `list_activities`' description lists my type keys with counts, a parent as `running (2; 4 incl. children)`.
  - `func (tools *Tools) Run(ctx, name, arguments string) ToolResult`

- [ ] **Step 1: Failing tests**, using the field lists above verbatim:
  - `TestListActivitiesFields` (names, units; no `owner*`, no lat/long), `TestListActivitiesTypeFilter` (parent key includes children).
  - `TestGetActivityRunShallow` / `…RunFull` (full adds `splits`), `TestGetActivityStrength`, `TestGetActivityDefaultRule` (a `mobility` activity: bookkeeping, name fields and GPS gone; `id` kept), `TestGetActivityNeverSendsName` (no `ownerFullName`/`ownerDisplayName` value anywhere in shallow or full, any type).
  - `TestGetSleepShallow`, `TestGetSleepFull`, `TestGetDailyShallow`, `TestGetHRV`, `TestGetVO2Max`.
  - `TestToolMissingFieldsOmitted` (Review Focus 4), `TestToolResultCut` (Review Focus 5: > 20,000 chars → cut to whole items, valid JSON, `note`, `ErrCode = "truncated"`).
  - `TestToolBadRange` (from > to, > 366 days, bad date → `bad_range`), `TestToolUnknownID` (`not_found`), `TestToolUnknownName`, `TestToolBadArguments` (invalid JSON), `TestToolStoreFailure` (decision 19: a failed store read → `read_failed`, with the cause in the message).
  - `TestUnits` (pace from m/s `2.9 → "5:45"`, `h:mm:ss`, km 2 decimals, sleep `h:mm:ss`).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement; the default rule walks the JSON (drop list + snake_case). **Step 4:** PASS, coverage ≥ 95%.
- [ ] **Step 5:** commit `feat(chat): data tools with picked fields`.

### Task 5: Chat turns

**Files:**
- Create: `internal/chat/service.go` (start/send, one turn per chat, background goroutines), `internal/chat/turn.go` (round loop), `internal/chat/prompt.go`, `internal/chat/replay.go` (rows → `llm.Message`, N5 fill), `internal/chat/hub.go` (N10), tests.

**Interfaces:**
- Consumes: `llm.Client.Chat` (Task 3), `Tools` (Task 4), store chats (Task 1), worker status (Task 2; read only, decision 23).
- Produces:
  - `type Model interface { Chat(ctx, []llm.Message, []llm.Tool) (llm.Reply, error) }` (the `*llm.Client` satisfies it; tests use a fake).
  - `type SyncState interface { Status(ctx context.Context) garminsync.Status }` (decision 23: read only)
  - `type Service struct{...}`; `func NewService(store *store.Store, model Model, tools *Tools, sync SyncState, location *time.Location, now func() time.Time) *Service` (`model` nil = not connected)
  - `func (service *Service) Start(ctx, text string) (store.Chat, error)`; `func (service *Service) Send(ctx, chatID int64, text string) error`; `func (service *Service) Running(chatID int64) bool`; `func (service *Service) Subscribe(chatID int64, afterSeq int) (<-chan Event, func())`; `func (service *Service) Connected() bool`; `func (service *Service) Shutdown()` (N6)
  - `type Event struct { Kind string; Row *store.Message; Running bool }` with `Kind` `row` | `turn`
  - `var ErrNotConnected`, `ErrTextEmpty`, `ErrTextTooLong` (8,000).

- [ ] **Step 1: Failing tests** (fake model scripted reply by reply, fake sync):
  - `TestTurnAnswersWithoutTools` (rows: user, assistant; `turn` events true then false).
  - `TestTurnRunsTools` (assistant with 2 tool calls → 2 tool rows with `tool_name`, `tool_args`, `duration_ms` → final reply; replay sent to the model in that order).
  - `TestTurnRoundCap` (model always calls a tool → after round 8 a "answer with what you have" system message; `errors` row `round_cap`); `TestTurnRoundCapAnsweredStillLogged` (the extra call answers normally → reply saved at round 9; `round_cap` still logged, linked to the round-8 assistant row).
  - `TestMessageMidTurnStartsNewTurn` (Review Focus 1: message arrives during round 1's tool run → old turn ends after tool rows; new user row has turn 2; the model's next call sees tool results before the new user message).
  - `TestMessageDuringModelCall` (N4: the call finishes, its tools run, then turn 2 starts with the new message).
  - `TestReplayFillsMissingToolResult` (Review Focus 2 / N5).
  - `TestModelErrorSavesErrorRow` (assistant row `is_error`, `errors` type `model`, `link_id` = row id; turn ends; no retry).
  - `TestToolErrorSavesErrorRow` (tool row `is_error`, `errors` type `tool`, code from `ToolResult.ErrCode`); `TestErrorRowsLeftOutOfReplay` (decision 29: a failed assistant row is left out of the next replay); `TestToolErrorResultKeptInReplay` (decision 29: a tool error row's result is replayed as saved, not N5's `interrupted`).
  - `TestTurnRowsCarrySyncState` (rows `data_fresh` from `LastSyncDone`, `sync_id` = `LastSyncID`; a turn never waits for a running sync — decision 23).
  - `TestPromptDataLine` (`data: stale` when the last sync failed; `data: fresh` after it turns done mid-turn, per model call).
  - `TestPromptHasDateAndTypes`; `TestStartTitle` (first 60 characters, cut at a word); `TestSendChecks` (empty, whitespace, 8,001 chars, unknown chat, not connected).
  - `TestHubTwoListeners` and `TestHubAfterSeq` (subscribe with afterSeq gets stored rows after it, then live ones, none twice); `TestHubSlowListenerDropped` (N10).
  - `TestShutdownStopsTurn` (N6).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement; one goroutine per running turn; a per-chat mutex guards "running" and the pending-message flag; rows are saved before they are published. **Step 4:** PASS with `-race`, coverage ≥ 95%.
- [ ] **Step 5:** commit `feat(chat): turns with tools, mid-turn messages, sync wait, live rows`.

### Task 6: Chat routes and stream

**Files:**
- Create: `internal/server/chats.go`, `internal/server/chats_test.go`
- Modify: `internal/server/server.go` (routes; `New` takes a `ChatService` interface), `cmd/vibe-training/main.go` (build `llm.Client` when the key is set, `chat.NewService`, call `Shutdown` on stop; the stream route has no write timeout via `http.ResponseController`).

**Interfaces:**
- Consumes: `chat.Service` methods (Task 5) behind `type ChatService interface` in server.
- Produces routes: `GET /api/chats`, `POST /api/chats`, `GET /api/chats/{id}`, `POST /api/chats/{id}/messages`, `GET /api/chats/{id}/stream`, `GET /api/chats/status` (N8). JSON rows use decided item 4's fields: `id`, `seq`, `turn`, `role`, `created_at`, `content` (user/assistant only), `tool_name`, `tool_args`, `is_error`, `error_message`, `data_fresh`.

- [ ] **Step 1: Failing tests:** `TestChatsList`, `TestStartChat` (201 + chat JSON), `TestStartChatChecks` (400 empty/long/bad JSON, 503 not connected), `TestSendMessage` (202; 404 unknown; 400 checks), `TestGetChatRows` (tool rows have no `content`; `error_message` filled; `turn_running`), `TestStreamEvents` (`event: row` with `id: seq`, `event: turn`; on open: rows after seq, then the current `turn` — decision 24b; no `waiting` event — decision 23), `TestStreamLastEventID` (header `Last-Event-ID: 3` → rows from seq 4) and `?after=3` for the first open, `TestStreamTwoClients` (Review Focus 3), `TestChatRoutesNeedLogin` (all 6 → 401), `TestChatResponsesNeverLeakKeys`, body limit 16 KB on POSTs.
- [ ] **Step 2:** FAIL. **Step 3:** implement (stdlib SSE: `text/event-stream`, flush per event, heartbeat comment every 25 s). **Step 4:** PASS.
- [ ] **Step 5:** commit `feat(server): chat routes and live stream`.

### Task 7: Chat page

**Files:**
- Create: `web/src/api/chats.ts` (+ test), `web/src/features/chat/ChatPage.tsx`, `ChatList.tsx`, `ChatView.tsx`, `ChatRow.tsx`, `MessageBox.tsx`, `useChatStream.ts`, tests next to each.
- Modify: `web/src/Session.tsx` (state `chat`), `web/src/features/home/Home.tsx` (Chat button), `web/package.json` (`react-markdown`, `remark-gfm`, exact versions like the others).

**Interfaces:**
- Consumes: Task 6 routes; `useSyncTimer`'s start function for `new_chat`.

- [ ] **Step 1: Failing tests:**
  - `ChatList`: newest first; New chat calls `onSync("new_chat")` and opens a blank chat.
  - `ChatView`: first send calls `POST /api/chats` then opens the stream; later sends `POST …/messages`; the box stays enabled while a turn runs (N4); Send is disabled while the sync state is `syncing` or `throttled` (decision 23); a grey "Thinking…" line shows while a turn runs (decision 27).
  - `ChatRow`: user text; reply as Markdown (a table renders as `<table>`; `<script>` in content shows as text, no element); tool row → action line from `tool_name` + `tool_args` (e.g. `get_sleep 2026-12-01 – 2026-12-08`, `get_activity 123 (full)`); in-between assistant text grey (decided item 5); error row with `error_message`; a stale mark on rows with `data_fresh = false`.
  - Sync line (decision 23: the page polls `GET /api/data/status`, reusing the Data page's status query): "Syncing…" / "Garmin is throttling, retrying 14:32" + **Stop sync and use old data** (calls `POST /api/data/sync/stop`); Send disabled while it shows.
  - "LLM not connected: set `LLM_API_KEY`" from `GET /api/chats/status`; box disabled.
  - `useChatStream`: appends rows by `seq` without duplicates; reconnect passes the last seq; `turn` events set running; a stream error is logged to the browser console (decision 25: no extra recovery beyond EventSource's own reconnect; a 500 on open ends it).
- [ ] **Step 2:** FAIL. **Step 3:** implement (bare page, Back button like Data). **Step 4:** `make test` PASS, coverage ≥ 95%.
- [ ] **Step 5:** commit `feat(web): chat page`.

### Task 8: README, settings, docs

**Files:** `README.md`, `.env.example`, `CLAUDE.md` (layout: `internal/llm/`, `internal/chat/`), `docs/designs/2026-12-08-stage-3-chat-context-design.md` (the `new_chat` trigger now comes from the page).

- [ ] **Step 1:** README: LLM settings (`LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`, default model and its rough cost); getting an OpenRouter key; the Chat page; the **privacy section** (design: what goes to the provider — chat messages, picked Garmin fields; what never goes — my name, GPS, keys; the provider's policy applies, pointer to OpenRouter's data settings; a local provider such as Ollama keeps everything on the machine). Stage 3 status line.
- [ ] **Step 2:** `.env.example` gains the three settings with comments.
- [ ] **Step 3:** `make lint`; commit `docs: chat settings, privacy, layout`.
