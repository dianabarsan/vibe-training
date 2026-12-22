# Actions and data: assign each to a feature

Every action the app takes and every table it keeps, as built today. Fill the
**Feature** column. Your features so far (Q3 in
`docs/designs/2026-12-13-feature-list-questions.md`): about-me, chat (includes
running chats), memory (remember + forget), garmin-sync.

Columns: **Who starts it** is the web page (a route), the model (a tool) or
the app itself (background). **Today** is where the code lives now.

## Actions

### Login

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| Is the server up (`GET /healthz`) | anyone | `server/server.go` | — | /server/server.go |
| Log in (`POST /api/login`), rate limited | page | `server/auth.go`, `auth/` | — | auth/login.go |
| Log out (`POST /api/logout`) | page | `server/auth.go`, `auth/` | — | auth/login.go |
| Am I logged in (`GET /api/me`) | page | `server/auth.go` | — | auth/login.go |
| Make a password hash (`hash-password`) | you, in a terminal | `auth/hashcmd.go`, `cmd/vibe-training` | — | cmd/vibe-training |
| Serve the React files | browser | `server/webapp.go` | — | `server/webapp.go` |

### Garmin data

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| Close syncs a crash left open, then sync on start | app | `garminsync/worker.go` `Run` | all Garmin data tables, `syncs`, `errors` | `garminsync/sync.go` |
| Start a sync (`POST /api/data/sync`) | page | `server/data.go`, `garminsync` `Sync` | same | `garminsync/sync.go` |
| Stop a sync (`POST /api/data/sync/stop`) | page | `server/data.go`, `garminsync` `Stop` | `syncs` | `garminsync/sync.go` |
| Fetch an older year (`POST /api/data/fetch-year`) | page | `server/data.go`, `garminsync` `FetchAnotherYear` | same as sync | `garminsync/sync.go` |
| Sync status for the Data page (`GET /api/data/status`) | page | `server/data.go`, `garminsync` `Status` | `sync_progress`, `syncs`, `sync_failures`, counts of data tables | `garminsync/sync.go` |
| List activities (`GET /api/data/activities`) | page | `server/data.go` | `activities` | `garminsync/activities.go` |
| One activity's splits (`GET /api/data/activities/{id}/splits`) | page | `server/data.go` | `splits` | `garminsync/activity-splits.go` |
| `list_activities`, `get_activity` | model | `chat/tools_activities.go` | `activities`, `splits` | `garminsync/activities.go` |
| `get_sleep`, `get_daily`, `get_hrv`, `get_vo2max` | model | `chat/tools_health.go` | `health_days` | `garminsync/health.go` |

### Chat

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| List chats (`GET /api/chats`) | page | `server/chats.go` | `chats` | `chat/chats.go` |
| Start a chat with a first message (`POST /api/chats`) | page | `server/chats.go`, `chat` `Start` | `chats`, `messages`, `documents` | `chat/new.go` |
| Send a message (`POST /api/chats/{id}/messages`) | page | `server/chats.go`, `chat` `Send` | `messages`, `documents` | `chat/turn.go` |
| Run a turn: call the model, run its tools, save the reply | app, after start/send | `chat/turn.go`, `chat/service.go` | `messages`, `documents`, `errors` | `chat/turn.go` |
| Is a turn running (`GET /api/chats/status`) | page | `server/chats.go`, `chat` `Running` | — | `chat/turn.go` |
| One chat's messages (`GET /api/chats/{id}`) | page | `server/chats.go` | `chats`, `messages` | `chat/chats.go` |
| Live updates of a turn (`GET /api/chats/{id}/stream`) | page | `server/chats_stream.go`, `chat/hub.go` | `messages` (catch-up) | `chats/stream.go` |
| End open streams on shutdown | app | `server`, `chat` `Shutdown` | — | `chats/stream.go` |
| Build the system prompt (date, activity types, memory entries, rules) | app, each turn | `chat/prompt.go`, `chat/turn.go`, `chat/tools.go` | `activities`, `memories` | `chat/prompt.go` |
| `get_chat` | model | `chat/tools_search.go` | `chats`, `messages` | `chat/service.go` |

### About-me

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| Show about-me and all entries (`GET /api/memory`) | page | `server/memory.go` | `about_me`, `memories` | 'memories/about-me.go' |
| Old about-me versions (`GET /api/memory/me/versions`) | page | `server/memory.go` | `about_me` | 'memories/about-me.go' |
| Save the about-me block (`PUT /api/memory/me`) | page | `server/memory.go`, `memory` `Save` | `about_me` | 'memories/about-me.go' |
| Split about-me into entries with the model | app, after save | `memory/splitter.go` | `about_me`, `memories` | 'memories/about-me-splitter' |
| Split again (`POST /api/memory/me/split`) | page | `server/memory.go`, `memory` `SplitAgain` | `about_me`, `memories` | 'memories/about-me-splitter' |
| Split a pending version on start | app | `memory/splitter.go` `Start` | `about_me`, `memories` | 'memories/about-me-splitter.go' |
| `get_about_me_history` | model | `chat/tools_memory.go` | `about_me` | 'memories/history.go' |

### Memory entries

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| Edit an entry (`PUT /api/memory/{id}`) | page | `server/memory.go` | `memories`, `memory_archive`, `documents` | `memories/memories.go` |
| Delete an entry (`DELETE /api/memory/{id}`) | page | `server/memory.go` | `memories`, `memory_archive`, `documents` | `memories/memories.go` |
| `remember` | model | `chat/tools_memory.go` | `memories`, `memory_archive`, `documents` | `memories/service.go` |
| `forget` | model | `chat/tools_memory.go` | `memories`, `memory_archive`, `documents` | `memories/service.go` |
| Check an entry (one line, key, date, reason) | app, before each write | `memory/check.go` | — | `memories/validate.go` |

### Search

| Action | Who starts it | Today | Tables | Feature |
|---|---|---|---|---|
| Embed pending pieces in rounds | app, on wake and at start | `search/embedder.go` | `documents`, `errors` | `history/embed` |
| Search status (`GET /api/search/status`) | page | `server/search.go`, `search` `Status` | `documents` (counts) | `history/status` |
| `search_past` | model | `chat/tools_search.go`, `search` `EmbedQuery` | `documents`, `messages` | `history/search` |

## Data (tables)

| Table | What it holds | Written by | Read by | Feature |
|---|---|---|---|---|
| `activities` | one row per Garmin activity | sync | data routes, activity tools, system prompt | |
| `splits` | per-km splits of a run | sync | splits route, `get_activity` | |
| `health_days` | sleep, HRV, daily stats per day | sync | health tools | |
| `refused_kinds` | health kinds Garmin refused, from which day | sync | sync | |
| `sync_progress` | how far back the data goes | sync | sync, status route | |
| `sync_failures` | items that failed to fetch, to retry | sync | sync, status route (skipped count) | |
| `sync_log` | log of sync steps | sync | sync | |
| `syncs` | one row per sync run | sync | status route | |
| `chats` | one row per chat | chat | chat routes, `get_chat` | |
| `messages` | every message in a chat | chat, `remember`/`forget` (tool rows) | chat routes, stream, `get_chat`, `search_past` | |
| `about_me` | each version of the about-me block | about-me save, splitter | memory routes, `get_about_me_history` | |
| `memories` | current memory entries | splitter, `remember`, `forget`, edit, delete | memory routes, system prompt | |
| `memory_archive` | replaced or removed entries | `remember`, `forget`, edit, delete | — (embedded via `documents`) | |
| `documents` | searchable pieces and their vectors | chat (messages), memory changes, embedder | embedder, `search_past`, search status | |
| `errors` | failures, by type: `model`, `tool`, `embedding`, `sync`, about-me split | chat turn, embedder, sync, about-me split | chat (joined to `messages` for the error under a reply), about-me (joined for the split error); the list by type is tests only | `errors` |

## Shared parts (not actions)

| Part | What it is | Today | Feature or shared? |
|---|---|---|---|
| Config | reads env vars | `config/` | shared |
| Model client | chat and embeddings API calls | `llm/` | /llm with the notes in the feature list file |
| Database open + migrations | opens SQLite, runs SQL files | `store/store.go`, `store/migrations/` | store ok for generic data stuff. feature data stuff moved to each feature. |
| Session + password + limiter | login building blocks | `auth/` | in auth |
| Broadcast | events between features (decision 8) | not built | feature |
| Units and action lines | km/pace formats, "checked your sleep" lines | `chat/units.go`, `chat/actionline.go` | `formatters/`  |

## Questions about your answers

Write your answer under each one.

### A1. `chats/stream.go` and `chat/`

The stream and shutdown rows say `chats/stream.go`; every other chat row says
`chat/`. Is `chats` a separate package, or the same `chat` package?

Answer: `chats/stream.go` lives in `chats/`, the same package as the rest of chat; the stream and chat are too tightly connected to split. (chat, 2026-12-13)

### A2. About-me and memory: one package?

Q3 in the feature list names about-me and memory as two features. Here both
go in `memories/`. Is `memories` one feature holding both, or two features
sharing a folder?

Answer: One feature, `memories`, with two endpoint groups (about-me and entries). (chat, 2026-12-13)

### A3. `history/`

Search rows go to `history/embed`, `history/status`, `history/search`. Is
`search` renamed `history`? Are `embed`, `status` and `search` files in one
package, or packages of their own?

Answer: Yes, `search` is renamed `history`: we search the chat history. Memories are not searched; they work like a cache that is always loaded. (chat, 2026-12-13)

### A4. Tool files and decision 1

Decision 1 says each feature has its own `tools.go`. Here the tools land in
`garminsync/activities.go`, `garminsync/health.go`, `chat/service.go`,
`memories/history.go`, `memories/service.go` and `history/search`. Does
decision 1 still hold (one `tools.go` per feature), or do tools live beside
the code they use?

Answer: Decision 1 holds: one `tools.go` per feature. (chat, 2026-12-13)

### A5. `store` or `db`

Here: "store ok for generic data stuff". Q1 in the feature list: "`store`
renamed to `internal/db`". Which name?

Answer: `db`. (chat, 2026-12-13)

### A6. Broadcast as a "feature"

Broadcast has no routes, tools or tables. Today a feature is what goes in the
server's list (decision 4). What does "feature" mean for broadcast?

Answer: Decided later. (chat, 2026-12-13)

### A7. Action lines in `formatters/`

An action line is the short text a page shows for a tool call ("checked your
sleep"). Today `chat/actionline.go` knows the name of every tool. With tools
spread over features, `formatters/` would need to know every feature's tools.
Who owns each tool's action line?

Answer: Action lines need rethinking; tracked as a to-do in `docs/future-issues.md`. (chat, 2026-12-13)

### A8. Tables

The **Feature** column of the Data table is empty. Which feature owns each
table? Three are shared today:

- `documents`: written by chat (messages), memory changes and the embedder;
  read by search.
- `messages`: written by chat and by `remember`/`forget` (tool rows).
- `errors`: written by chat, the embedder, sync and the about-me split; read by chat and about-me through joins.

Answer: Tables (the migrations) live in `db/`; each feature has its own queries. (chat, 2026-12-13)
okwhy can