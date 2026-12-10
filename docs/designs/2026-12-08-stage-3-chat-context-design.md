# Stage 3: Chat with context (memory, past chats, data tools) — design

Status: approved · 2026-12-08
Parent design: `docs/designs/2026-12-04-training-app-design.md` (this stage replaces the old order; see "Changes to the main design")

**Build order** (decided 2026-12-09): stage 3 is built as four plans: 3a sync and errors (done), 3b chat with data (done), **3c memory**, 3d past search. Search was split out of 3c so memory can be used sooner.

## Why

The experience depends on how well the model handles context: what it always knows about me, what it can find from the past, and how it reads my training data. Summaries, dashboards and run suggestions will all be shaped by what we learn here, so the context framework comes first, before the dashboards and before any summaries.

I want the model to remember things the way a coach would. If I said five weeks ago, on a Sunday, that my ankle hurt, it should know. If my bench press default goes from 30 kg to 40 kg, it should know the new value without digging. If it once suggested something and I corrected it, that correction should count later.

## Goals

- **LLM connection.** Any OpenAI-compatible chat API with tool calling (OpenRouter first), plus that provider's embeddings endpoint.
- **Chat page.** Short chats: "New chat" starts fresh, and a list shows old chats. I can open an old chat, read it and keep going in it.
- **Memory**, sent in every prompt:
  - **About me:** my goal, injuries, training style and preferences. I write it as a block on the Memory page; the model splits it into entries. Changing it from chat is Todo.
  - **Model notes:** facts the model decides to keep ("bench default 40 kg") and **coach notes**, its own judgments with a reason ("easy target 6:00, app says 6:10; HR falling at the same pace").
  - An update replaces the entry. The old version is not lost: it goes to past-search (below).
- **Past search (RAG).** Every chat message is stored with its date and an embedding, one piece per message: my messages and the model's replies separately, as two kinds, so the model can find it by meaning ("ankle sore" also finds "foot pain"). Old versions of memory entries are stored the same way.
- **Data tools.** The model reads my stored Garmin data (activities, run splits, strength exercises, daily health) through tools over the app's own database.
- **Visible.** The chat shows what the model did: "Searched past chats: ankle", "Read 12 activities", "Saved: bench default 40 kg".
- **README:** how to get an LLM key, pick a chat and embedding model, and set the new settings.

## Non-goals

- **Model evals:** a test framework that runs real models against seeded training data and checks whether answers improve, so context can be tuned until careless prompts still get good results. A separate project and the next stage, designed on its own right after this one. This stage only keeps the chat loop callable from Go code with any database and provider, which it needs anyway for its own tests.
- Dashboards and calculations (volume, load, best efforts, paces, race predictions): stage 5, after evals.
- History summary or any other summary: later, shaped by what this stage teaches us.
- Suggest a run, and with it the `suggestion` and `correction` kinds in past search: they arrive with that feature.
- `garmin-mcp` tools. Per-second series come later, only when a chat actually needs them.
- Automatic search before each turn, and a memory-extraction pass after each chat (approaches B and C below). Added later only if approach A proves to miss things.
- Trimming long chats. If one ever gets too long, we deal with it then. (agreed)
- Streaming replies token by token (rows stream, item 11). (agreed)
- Deleting chats. (agreed)
- Hosting: Fly is dropped; see `2026-12-08-drop-fly-design.md` and `2026-12-08-hosting-options.md`.

## Anti-goals (failure even if it works)

- The model changes about-me (including my goal) without me asking for it.
- The model saves or changes memory where I can't see it.
- A memory entry holds a number the app calculates, so the two can disagree. Calculated numbers always come fresh from the app. A coach note can hold a different number, but only labelled as the model's judgment, with its reason.
- The LLM key or Garmin key reaches the browser, the LLM, the logs or an error message. (agreed)
- A chat message is lost because the embeddings call failed: it is saved first, its embedding marked pending and retried. (agreed)
- Real LLM calls in `make test`. Real models run only in evals. (agreed)
- Over-abstraction: plugin systems, registries or interfaces with one implementation. New kinds of memory or searchable text must be easy to add, as a new value plus the code that writes it.

## Constraints

- Everything in `docs/guidelines/` and the review loop in `docs/guidelines/review.md`.
- **The LLM client is our own, plain `net/http`** (decided, after looking at the official OpenRouter Go SDK: beta, built for OpenRouter only). Two OpenAI-compatible endpoints, chat completions with tool calling and embeddings, so any OpenAI-compatible provider works, as the main design says. **One provider for chat and embeddings** (decided): four settings, `LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`, `EMBEDDING_MODEL`. Changing provider means changing these and restarting; changing the embedding model also means re-embedding every stored piece once.
- Storage stays portable to Postgres: standard SQL, goose migrations. Embeddings are stored as plain BLOBs and compared in Go, no vector extension (agreed: a few thousand pieces a year take milliseconds; move to a vector extension later if it ever grows too big).
- Local ports: app 47813, Vite 47814.
- Budget: under ~$10 a month for the model ("less than a Strava subscription").
- All new API routes are behind login. (agreed)

## Approaches considered

| Approach | Trade-off | Decision |
|---|---|---|
| **A. Tools only.** Each turn sends date + memory; the model calls tools for search, memory edits and data. | One mechanism, every action shows in the chat. Risk: the model forgets to search. Memory covers the main case (the ankle is a note, not something to search for). | **Chosen** |
| B. A + automatic search: the app searches past chats with my message and adds the top hits. | Better recall without asking, but tokens on every turn and noisy hits. | Later, if A misses things |
| C. A + a memory pass after each chat: a second call pulls facts out of the finished chat. | The model needn't remember to save mid-chat, but an extra call each time and notes I never saw being made. | Later, if A misses things |

Other choices made in the conversation:

| Question | Options | Decision |
|---|---|---|
| Stage scope | framework only / chat + memory + past search / that + data tools | **Chat + memory + past search + data tools** ("chat needs to see my data") |
| How chat sees data | tools over our DB / `garmin-mcp` / both | **Tools over our own DB** for now |
| Chat shape | many short chats / one endless thread | **Many short chats**, old ones can be reopened |
| Estimates | app formula + model judgment / model does all estimates | **App formula as baseline, model judgment as coach notes** |
| Goal | separate setting / in memory | **In memory, as part of about-me.** Text only; the app (stage 5) predicts times for 5 km, 10 km, half and full, and the model picks the one that matches |

## Decided (with me)

- **Memory vs past search.** Memory is short, current, and in every prompt. Past search is everything else: old chats and old versions of memory entries, found only when the model searches.
- **Memory is a live profile.** An update replaces the entry; the old version moves to past search. So memory always holds the latest value, and past search holds the trail ("When did my easy target change, and why?").
- **About me** holds goal, injuries, training style. In this stage it changes only when I edit my block; changing it from chat is Todo.
- **Model notes** (facts and coach notes) are written by the model. The Memory page shows and edits everything.
- **Coach notes** carry a reason and a date and are shown as the model's judgment, not as a measurement.
- **Disagreements are reported.** When the model's own calculation disagrees with the app's calculation, the model says so plainly, because it means a fault somewhere in the system. This covers the same number worked out two ways (the app says best 5 km 27:40, the model's sum of splits says 28:10). A deliberate judgment that differs from the app (a coach note "easy 6:00, app says 6:10") is not a fault and is not flagged as one. App calculations arrive in stage 5, so the rule applies from then on.
- **What can be searched:** my messages, the final replies and old memory versions in this stage. Suggestions and corrections are added with Suggest a run.
- **Chats:** the model can open a whole chat found through search (`get_chat`), and I can reopen and continue any old chat.
- **Data tools** read the app's own SQLite copy, not Garmin live.
- **Keeping the copy fresh.** The server now runs for weeks on a VM, so a sync at server start is no longer enough. A sync also runs when I open the app, and when I start a new chat, using the stage 2 sync (new data plus the last 2 days). Also **every 15 minutes while the app is open** (even in a background tab; the page runs the timer, so nothing syncs when no tab is open), so the data and later the dashboards never go stale without a chat. No timer when the app is closed, and no "data as of" warnings for me to watch.
- **No answers from stale data.** While a sync runs (`syncing`) or Garmin throttles it (`throttled`), the page disables Send and shows "Syncing…" or the throttle retry time, so no message is sent and no tokens go on answers from old data. The server never holds a turn (plan decision 23).
  - If Garmin throttles, the chat shows why ("Garmin is throttling, retrying 14:32") with the **Stop sync and use old data** button (`POST /api/data/sync/stop`).
  - **A failed sync does not block Send.** After it fails, the page allows Send again; the message uses the stored data, the model is told the newest data may be missing, the message rows get `data_fresh = false`, and the failure is in `errors` (decided: I don't want to babysit the UI).
  - The **Stop sync and use old data** button stops the running sync; it sends no message. The next Send uses the data already stored and the model says the newest data may be missing ("I don't see a run today yet"). The stage 2 sync is resumable, so the next sync picks up where this one stopped.
  - **Logged:** a stopped sync shows as `outcome = stopped_by_user` in `syncs`, and every message row sent without a finished sync has `data_fresh = false` in `messages` (see item 9).
- **Approach A**, tools only.

## Shape

A summary of the decisions recorded under "Decided together". If the two ever disagree, that section wins.

```
 Chat page ──POST /api/chats/{id}/messages──▶ chat loop
                                               │  prompt = system + today + memory + chat so far
                                               ▼
                                         LLM provider ◀─┐
                                               │ tool calls
                                               ▼        │
                     ┌─────────────── tools ────────────┘
                     │ data:    list_activities, get_activity, get_sleep, get_daily, get_hrv, get_vo2max
                     │ past:    search_past, get_chat, get_about_me_history
                     │ memory:  remember, forget
                     ▼
                  SQLite: activities/health (stage 2), chats, messages, errors, syncs,
                          about_me, memories, memory_archive, documents
```

As they are saved: each of my messages becomes a `user_message` document and each final reply a `model_reply` document, and their embeddings are fetched.

### Storage

The tables are decided under "Decide together", item 9.

### Tools the model gets

Decided field by field; details under "Decide together", item 10.

| Tool | Does |
|---|---|
| `list_activities(from, to, type?)` | One row per activity, filtered by dates and Garmin type key (a parent key includes its children) |
| `get_activity(id, full?)` | One activity, picked fields by type (run, strength, default); full adds per-km splits where they exist |
| `get_sleep(from, to, full?)` | Nights, shallow or the whole stored JSON |
| `get_daily(from, to, full?)` | Daily summaries, picked fields |
| `get_hrv(from, to, full?)` | Night HRV and baseline |
| `get_vo2max(from, to, full?)` | VO2 max estimates |
| `search_past(query, kind?, from?, to?)` | Up to 5 hits above a cutoff |
| `get_chat(id)` | A past chat, text and action lines only |
| `get_about_me_history()` | Every version of my block |
| `remember(kind, key, text, reason, date?, approx?)` | Add or replace a `fact` or `coach_note`; reason required for coach notes |
| `forget(key, reason)` | Remove a chat entry; reason required |

### Screens

**Decided: bare pages this stage**, plain and working, in the same style as the Data page, no visual design work. Look and layout get a design pass later. What each page holds is under "Decide together", item 12.

## Decided together

Decided one at a time with Diana. Many are first tries: the evals stage (next) then tests them against real models and we change them based on the results.

1. Does the model save notes on its own right away (with a visible line and undo), or propose them for me to accept? **Decided: right away**, with a line in the chat ("Saved: bench 40 kg"). A wrong note is fixed or deleted on the Memory page; undo comes later (see Todo). Careless prompts come with careless clicks, so asking to accept would lose notes.
2. What the model sees of earlier tool use on later turns and in reopened chats: text and action lines only, or full tool results. **Decided (first try): full replay.** Every tool call and its result are stored as sent, and the whole chat is replayed each turn, including reopened chats. Evals will compare it with text-only on answer quality and tokens.
3. Is about-me one block of text, or keyed entries like model notes? **Decided (first try): both.** I edit a block of text; the model edits keyed entries. How the two relate is still open (3a).
   - **3a. Decided: conflicts are reported, not resolved by the model.** When the block and an entry disagree (block "half 12 Apr", entry "10 km March"), the model says it sees two different goals, and I update my block. The model doesn't pick a winner.
   - **3b. Decided: block entries are rebuilt, chat entries stay.** When I save the block, the entries that came from it are dropped and rebuilt from the new text. Entries added during conversations stay. So there are two sources of entries: from my block (replaced on every save) and from chats (kept until changed or deleted). How the block becomes entries is still open (3c).
   - **3c. Decided (first try): the model splits the block.** On save, one model call reads the block and writes keyed entries (`goal`, `injury_ankle`, …), so their keys can match the ones chats use. The Memory page shows the result so I can check it. Costs one call per save; evals can check how often it misreads or drops a line.
   - **3d. Decided (first try): the prompt gets entries only**, the ones split from my block plus the chat entries. Not the block text. Matching keys make a clash plain (same key, two values). Because a bad split would hide a line from the model, I check the split on the Memory page after each save.
4. What the system prompt tells the model about saving, searching and changing about-me.
   - **4a. Decided: the system prompt lives in the code**, as a text file embedded at build time. Versioned in git, so every eval result ties to a commit. A change needs a rebuild.
   - **4b. Decided (first try): a basic prompt**, tuned later with evals. It covers: role (running and strength coach, short answers); today's date, time zone and units; read numbers through tools and never store calculated numbers in memory; save facts and coach notes right away, coach notes with a reason, update instead of duplicating; change about-me only when asked, and report a key with two values; search past chats when the past may matter and open the full chat when needed; report a calculation that disagrees with the app; say when a stopped sync means data may be missing.
5. How undo behaves, including after the entry changed since that save, and whether the model is told about an undo. **Decided: not in this stage.** Moved to Todo.
   - **Tool inputs are checked** (decided): date ranges at most 366 days (longer gets a readable error); results over ~20k characters are cut and the model is told to narrow the range; unknown ids get a clear error. Each lands in `errors` (`bad_range`, `truncated`, `not_found`).
   - **Embedding failures** (decided): the message row is saved first; its `documents` row is written with the embedding empty (pending) and retried on the next message only. Until then that piece isn't found by search. Each failure is logged in `errors` with **`type = embedding`**, and its `link_id` points to the pending `documents` row.
   - **Changing the embedding model** (decided): the app is blocked until every stored piece is re-embedded with the new model, so the job runs as one visible step and its cost is tracked. **Cost and time are stored per piece** on `documents` (`embed_tokens`, `embed_duration_ms`); a re-embed's cost is the sum over rows with the new model. **Only chat is blocked**, showing the progress ("Re-embedding: 1,240 / 3,800"); the Memory page, Data page and sync keep working. Pieces created meanwhile are embedded with the new model right away, so the job only handles rows whose `embedding_model` differs from the current one. **If an embedding call fails during the job, it stops** and chat shows the error ("Re-embedding failed: unknown model 'xyz'. Fix `EMBEDDING_MODEL` and restart."); the failure goes to `errors` (`type = embedding`), and the job resumes where it stopped on the next start. *Changed in 3d planning (plan decision 14):* no UI and no block: chat keeps working, `search_past` finds only pieces already embedded with the new model, and the server logs the progress; `GET /api/search/status` shows the counts for manual checks.
   - **Token use is also logged** (decided): one log line per model call and per embeddings call, with model, tokens and duration, never message text. The numbers are stored in the database as well (`messages`, `documents`).
   - **Safe display** (decided): model replies render as safe Markdown (lists, bold, tables, links), never raw HTML. Needs a small Markdown library in the web app that doesn't render HTML (e.g. `react-markdown`); which one is picked with me when we plan.
   - **README privacy section** (decided): what goes to the LLM provider (chat messages, memory, picked Garmin fields, text for embeddings); what never goes (my name, GPS, keys); that the provider's privacy policy applies, with a pointer to OpenRouter's data settings; that a local provider (Ollama) keeps everything on the machine.
   - **Without `LLM_API_KEY`** (decided): the app starts normally; sync and the Data page work, and the Chat page says "LLM not connected: set `LLM_API_KEY`". The key is a secret, never logged or sent to the browser. **Saving the about-me block without a key works, and the split waits**: the version is stored, the page shows "not split yet: LLM not connected", and the split runs at the first start with a key.
   - **Tool round cap: 8 per turn** (decided; evals check it). After 8 rounds the app tells the model to answer with what it has, and logs a `round_cap` error even if it then answers.
   - **`remember(kind, key, text, reason, date?, approx?)`**: `kind` is `fact` or `coach_note`. The same key replaces the entry (the old row moves to `memory_archive` and a `memory_archive` document). `date` defaults to now; `approx` only with a date. **`reason` is required for coach notes**: without it the tool returns an error, which lands in `errors` so evals see it. For facts the reason is optional.
   - **`forget(key, reason)`**: removes a chat entry (never a block entry: those are about-me). **`reason` is required.** The old row moves to `memory_archive` and a `memory_archive` document. Returns the removed text, or an error for an unknown key.
   - **`search_past(query, kind?, from?, to?)`**: returns up to 5 hits, best first, each with `date`, `approx`, `kind`, `text`, `link_id`, `score`. **Only hits above a match-score cutoff**; if nothing is close it says "no matches". Evals tune the cutoff.
   - **`get_chat(id)`**: returns text only: my messages, the final replies, and short action lines ("[read 12 activities]"). No old tool results; the model reads data fresh with the data tools if it needs it.
   - **`get_about_me_history()`**: returns every version of my block, each with its date.
   - **Data tools return picked fields**, chosen with me field by field, one data kind at a time. Stage 2 stores Garmin's JSON exactly as sent, so picking happens when a tool reads; nothing is lost and a field can be added later without refetching.
   - **Sleep has two levels.** Shallow (the default): when (date, sleep start and end local time), duration (sleep and nap time), score (overall value and qualifier), body (avg HR, SpO2 avg and low, respiration avg/low/high, avg sleep stress), Garmin's words (feedback, insight, personalized insight). Full: the stored JSON minus bookkeeping, keeping the stage timeline (`sleepLevels`) and sub-scores and dropping the per-minute series lists, for questions that need that detail. **One tool with a level** (`full`, off by default); `tool_args` shows when full was used. This is the pattern for every data kind.
   - **One tool per health kind:** `get_sleep`, `get_daily`, `get_hrv`, `get_vo2max`, each `(from, to, full?)`. The model fetches only what it needs, and `tool_name` shows what was read.
   - **`get_daily` shallow:** when (date), steps and floors, calories, heart rate (resting, min, max), intensity minutes, respiration, stress (avg, max, qualifier, time shares), Garmin's words (body battery feedback), body battery numbers (min, max, charged, drained, latest). Left out of shallow: body battery events, pulse ox, hydration, bookkeeping.
   - **`get_hrv` and `get_vo2max` shallow: every field except bookkeeping.** HRV: date, last night avg, weekly avg, last night 5-min high, baseline range (low upper, balanced low, balanced upper), status, feedback phrase; left out: `createTimeStamp`, `baseline.markerValue`. VO2 max: date, precise value, sport, sub-sport, cycling estimate if any; left out: the rounded value.
   - **`get_activity` for runs, shallow: all groups except splits** (when and what, distance and time, pace, HR, HR zones, training effect, Garmin's words, running form, power, fastest stretches, elevation, body, temperature, lap count, place name, run/walk split summary). **Per-km splits** (from the `splits` table) are left out of shallow and come with `full`. **GPS coordinates and bookkeeping are left out** (coordinates only confuse the model; the place name says where), **except `activityId`, which stays.** **Full for a run = shallow + per-km splits**; GPS and bookkeeping stay out of full too.
   - **`get_activity` for strength, shallow: everything except junk and bookkeeping** (when and what, time, HR and HR zones, per-exercise totals (category, sub-category, sets, reps, max weight, volume, duration), total sets and reps, training effect, Garmin's words, body). Junk left out: `avgElevation` (-500), `lapCount`, empty `splitSummaries`. `activityId` stays, as for runs. Full for strength = shallow (there are no per-km splits).
   - **Tools convert units**: readable values (pace as min/km, durations as h:mm:ss, distance in km, weight in kg, sleep as hours and minutes), never Garmin's m/s, grams or milliseconds. The model never does unit math. Field names are ours, not Garmin's.
   - **`list_activities(from, to, type?)`**: one row per activity: id, start (local), type, activity name, distance (km), duration, avg HR (the table's plain columns), plus from the raw JSON: pace (runs), training load, aerobic training effect, place name. Filtered by date range and by type. **Type uses Garmin's type keys and Garmin's own type tree** (`parentTypeId` in each activity), never groups of ours, so a new activity type is never lost: a parent key includes its children (`running` also returns `trail_running` and `treadmill_running`); a child key returns only itself. **`activities` gets a `parent_type_key` column**, filled from `raw` by a migration for existing rows and by the sync from then on, so the filter is plain SQL (`type_key = ? OR parent_type_key = ?`). The raw JSON has only the parent's id; its key comes from an activity of that type in my own data (running is typeId 1). **`activities` also gets `parent_type_id`**, always filled, so nothing is lost when the parent's key isn't known yet (a first indoor rowing session with no outdoor rowing ever); `parent_type_key` is filled once an activity of the parent type exists. **The model learns the type keys from the tool description**: when a chat starts, the app reads my types (with counts) from the data and puts them in `list_activities`' description (about 100 tokens); a parent key shows its own count and the total with its children (`running (2; 4 incl. children)`); a new type appears in the next chat. **My name never goes to the LLM**, shallow or full. **The place name stays** ("Timisoara"), so the model knows whether I'm home or travelling.
   - **`get_activity` by type, following Garmin's tree:** running's children (trail, treadmill) use the run rule, per-km splits in full included; strength uses the strength rule; **every other type** (mobility, HIIT, cycling, hiking, swimming, and any type I record for the first time) uses **the default rule**: everything except my name, GPS, junk and bookkeeping (`activityId` stays). A new type works on day one.
6. What happens to saves when a turn fails partway. **Decided:** my message, each tool call and each save are stored as they happen. If the provider fails or times out, what already ran stays, an error shows, and I resend. No rollback, no automatic retry.
7. Size limits on memory entries and on memory as a whole. **Decided:** each entry at most about 300 characters; no cap on the number of entries for now, and the Memory page shows the count.
8. How many chats and turns a month the default model is sized for. **Decided:** about one chat a day of about 10 turns, under ~$10 a month.
9. Table layout, indexes and column names. **Decided**, table by table:
   - **`memories`** (agreed): entries with `key`, `kind`, `text`, `source` (`block` or `chat`). One row per (key, source), so a block entry and a chat entry can share a key; that's the clash the model reports (3a). Saving the block drops and rebuilds the `source = block` rows. Keys name the topic, not the judgment (`easy_target`, `long_run_pace`, `weekly_km_cap`); a new judgment on the same topic replaces the old one, which goes to history. **Keys are free (first try):** the prompt tells the model to reuse an existing key for the same topic; evals count duplicates. Columns: `id`, `key`, `kind`, `source`, `text` (≤ ~300 chars), `reason` (coach notes), `about_me_id` (block entries: the version they were split from), `message_id` (chat entries: the message that saved it), `date` (when it became true, worked out once), `approx` (the model worked the date out); unique on (`key`, `source`). **`kind` and `source` stay separate:** `kind` is what it is, `source` where it came from; a goal set by telling the model is `about_me` + `chat`.
   - **`messages`** (agreed, all columns). **`turn` decided:** every message I send starts a new turn. If I send one while a turn is running, the current turn ends with the results of the tool calls already made, and the new turn starts with my new message and all the model calls after it. So a turn interrupted this way has no final reply of its own.: one row per provider message, saved as it happens. Columns: `id`, `chat_id`, `seq` (unique per chat), `turn` (which user message), `round` (loop 1–8, plus the extra cap-answer call at 9), `role` (`user`, `assistant`, `tool`), `content` (user text, reply, or the tool result exactly as sent back), `tool_calls` (assistant, as sent), `tool_call_id` (tool), `tool_name` and `tool_args` (tool, plain columns so loops can be found with standard SQL), `model`, `tokens_in`, `tokens_out` (assistant, per loop), `duration_ms` (assistant: model time; tool: tool time), `is_error`, `error_id` → `errors`, `created_at`. A failed model call still writes an `assistant` row with `is_error`, so every error has its place in the chat. Loops show as the same `tool_name` + `tool_args` more than once in a turn, or a turn reaching round 8. `model` is on assistant rows only.
   - **`about_me`** (agreed): one row per version of my block. Every save adds a row; the newest is current. Columns: `id`, `text`, `created_at`. **Old versions are read with a tool, not search:** `get_about_me_history()` reads straight from `about_me`, no embeddings, no copy in `documents` ("what was my goal in October?").
   - **`documents`** (columns agreed): the searchable past. Columns: `id`, `kind` (`user_message`, `model_reply`, `memory_archive`; later `suggestion`, `correction`), `date` (the one time field: a full timestamp, worked out once when the row is written, so the model never recalculates "5 weeks ago" each time it reads it), `approx` (true when the model had to work the date out). For a chat message the date is when it was sent, exact. **One piece per message** (decided): what I said and what the model said are searched separately, so "when did my ankle hurt?" matches my words, not the reply; `get_chat` gives the context around a hit. **`model_reply` is only the final reply of a turn** (the text that ends the loop, no tool calls); filler written alongside tool calls ("Let me check your sleep…") is not searched. **For a saved note, the model works out when the thing happened once, at save time** ("ankle hurt since last Sunday" said on 8 Dec → 2026-11-30, approx): `remember` takes an optional time and an approx flag, and the app stores a timestamp, never free text like "5 weeks ago". Old versions keep that time when they move to `memory_archive`. **Only chat entries go to `memory_archive`:** block entries dropped on a block save don't, because old block versions stay in `about_me` and `get_about_me_history()` reads them. `text`, `link_id` (the message id for `user_message` and `model_reply`, the `memory_archive` id for `memory_archive`; `kind` says which table), `embedding` (BLOB), `embedding_model`, `embedded_at` (empty means pending; retried later), `embed_tokens` and `embed_duration_ms` (what the embeddings call cost and how long it took, for every embedding, re-embeds included). No separate `created_at`.
   - **`memory_archive`** (agreed): when a memory entry is replaced, removed or edited by me, the old row moves here, so a `memory_archive` document always has something to link to, Memory page edits included. Same columns as `memories`, plus `archived_at`, `archived_by` (`model` or `me`), `archive_reason` (why it went: the `forget` reason, the new entry's reason on a replace, empty or typed by me on a Memory page edit) and `replaced_by_message_id` (the message that changed it; empty for Memory page edits). The searchable copy stays in `documents` (text and embedding), with `link_id` → `memory_archive.id`.
   - **`chats`** (agreed): `id`, `title`, `started_at`, `last_message_at` (list sorted newest first). Totals (tokens, errors, turns) are added up from `messages`, not stored. **Title: the first message cut to about 60 characters**, for now.
   - **`errors`** (agreed): every error in the app, one table. Columns: `id`, `at`, `type` (`tool`, `model`, `sync`, `embedding`), `tool_name` (tool only), `code` (short label when known: `not_found`, `bad_range`, `timeout`, `http_429`, `round_cap`, `throttled`, `failed`), `message` (readable one-liner), `detail` (free text: raw provider body, JSON, anything; parsed by debug tools, never by SQL). Indexed by (`type`, `at`).
   - **Stage 2 `sync_log` moves into `errors`**, since every row it holds is an error: `type = sync`, `code` = `throttled`/`failed`, `message` = reason, `detail` = JSON with phase, item, attempt and requests so far. A migration copies the old rows and drops `sync_log`. `sync_failures` stays: it's retry state, not a log. Errors only; the run itself goes in `syncs`.
   - **`syncs`** (agreed): the sync log, one row per sync run. Columns: `id`, `started_at`, `ended_at`, `duration_ms`, `trigger` (`server_start`, `app_open`, `new_chat`, `timer`, `refresh`), `from_day`, `to_day` (window fetched), counts saved (`activities`, `health_days`, `splits`), `outcome` (`done`, `stopped_by_user`, `failed`), `error_id` → `errors` (the error it failed with). Stage 2's `sync_progress.last_sync_at` stays: it's the state that sets the next sync window.
   - **Fresh or stale data on messages:** `messages` gets `sync_id` → `syncs` (the last sync when the message was sent) and `data_fresh` (true if that sync was done; false if stopped, failed, or still running). This also records "sync stopped by me" and "message sent without a finished sync". **Every row** carries them, not only the user's: a sync can finish in the middle of a turn (a long turn, or the app left open), so a later tool row can see newer data than the user message before it. A sync can start mid-chat from the 15-minute timer. **The turn keeps going**: sync and chat don't depend on each other, and each row's `sync_id` + `data_fresh` records what it saw.
   - **Errors link back with `link_id`:** the sync's id for `type = sync`, the message's id for `type = tool` or `model`. The `type` says which table it points to.
10. Tool JSON schemas and result shapes.
   - **No about-me changes from chat in this stage.** `update_about_me` is dropped for now: about-me changes only through my block on the Memory page. Moved to Todo.
11. API paths and response shapes.
   - **Paths (agreed):** chats: `GET /api/chats`, `POST /api/chats` (new chat, starts a sync), `GET /api/chats/{id}`, `POST /api/chats/{id}/messages`, `GET /api/chats/{id}/stream`. Memory: `GET /api/memory`, `GET /api/memory/me/versions`, `PUT /api/memory/me` (new version, then split), `PUT /api/memory/{id}`, `DELETE /api/memory/{id}`. Sync: `GET /api/data/status` (exists), **`POST /api/data/sync`** (renamed from stage 2's `POST /api/data/refresh`; used by app open, timer and Refresh), `POST /api/data/sync/stop` (new). `POST /api/data/sync` takes `{"trigger": "app_open" | "timer" | "refresh"}` in its body, stored in `syncs.trigger`; `server_start` is set by the server itself. *Changed in 3b planning:* the page sends `new_chat` when New chat is pressed (plan decision 7), so the body also accepts it.
   - **Decided: sending and streaming are separate.** `POST …/messages` saves my message and returns at once (it joins the running turn if there is one); the page keeps one `GET …/stream` open per chat. Reopening a chat with a running turn just opens the stream.
   - **Decided: the reply streams** with server-sent events. Each row (action lines, the reply, errors) is pushed to the page as it's saved, so I see progress live. Standard library only (`http.ResponseController` flushes; this route lifts the 30-second write timeout).
   - **Decided: a turn outlives the connection.** If I close the tab or the connection drops, the turn keeps running on the server and its rows are still saved; reopening the chat shows them, and a page that reopens a running turn joins its stream. Only one turn runs per chat at a time.
   - **Decided: a message sent during a running turn joins it.** The model sees it before its next round, like interrupting a coach. The provider requires every tool call to be answered before a new user message, so the message is inserted after the current round's tool results, before the next model call.
12. How the client moves between Chat, Memory and Data. **Decided:** same pattern as today (Home with buttons, Back on each page, no router).
   - **Home:** Chat, Memory and Data buttons, Log out. Opening the app syncs (`trigger: app_open`) and the page starts the 15-minute timer.
   - **Chat:** chat list (newest first) and New chat (starts a sync); an open chat shows my messages, replies (safe Markdown) and action lines (searches, reads, saves, errors); the message box can always send, even mid-turn; while a sync blocks: "Syncing…" or "Garmin is throttling, retrying 14:32" and the **Stop sync and use old data** button; "LLM not connected" without a key; re-embed progress during a model change.
   - **Memory:** my block (text box, Save; the split entries show under it, or "not split yet" without a key); chat entries with key, text, reason, date (and "approx"), edit and delete; past block versions with dates; the entry count.
   - Not this stage: browsing the memory archive, spend/token views, error views.
   - **Decided in principle: a sync status in the app header, on every page**, for any sync state (syncing, throttled with retry time, failed), because the 15-minute timer can sync from any page. Details designed with the screens.
13. How a chat gets its title. **Decided (for now):** the first message cut to about 60 characters.

Nothing is left to the builder: data structures and flows are decided together at each step.

## Todo (later)

- **Changing about-me (including my goal) from chat**: a tool or a `remember` kind, and how "only when I ask" is checked.
- **Undo** on a save line in the chat. Open when we pick it up: what happens if the entry changed since that save, and whether the model is told about an undo.
- **Sync status in the app header**, on every page (decided in principle; details designed with the screens; not in 3b).
- **Running knowledge for the model** (types of runs and such), so it uses my training vocabulary rather than its own idea of it. Options when we pick it up: a short run-types section in the system prompt, or a searchable coaching knowledge base. Evals show whether the model's own knowledge is enough.

## Changes to the main design

To be made in `docs/designs/2026-12-04-training-app-design.md` when this design is approved:

- **Stages:** 1 Bare app ✓ · 2 Garmin data ✓ · **3 Chat with context (this)** · 4 Model evals (agreed) · 5 Dashboards and calculations · 6 Strength load (basic; we come back to it later) · 7 Suggest a run (adds suggestions and corrections to past search) · 8 Context improvements (summaries, B/C if needed, `garmin-mcp` detail) · 9 Strength load, full · 10 Suggest a workout. Order of stages 5–10 decided.
- **Non-goal "polished long-term context management"** removed: context is now the foundation.
- **Goal:** no longer a separate setting. It's text in about-me. The app predicts times for 5 km, 10 km, half and full.
- **About me:** now part of memory: a block I write, split by the model into entries.
- **Anti-goal** "a casual chat message changes my goal or settings" becomes "the model changes about-me (including my goal) without me asking." In this stage the model can't change about-me at all; changing it from chat is Todo.
- **LLM context:** memory + tools over our DB; `garmin-mcp` only later, for per-second detail.
- **Open item "which model, what budget"** resolved: under ~$10 a month (agreed); default model: this stage uses one cheap model with good tool calling, chosen with me at build time; evals (stage 4) compare models on my data and set the real default (decided).
- Fly references: removed by `2026-12-08-drop-fly-design.md`.
