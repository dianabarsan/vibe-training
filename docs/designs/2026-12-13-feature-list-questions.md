# Feature list: open questions

Decisions 1 to 9 in `docs/designs/2026-12-13-refactor-findings.md` say code is
split by feature, but not which features there are or where today's code goes.
This doc lists today's code as it is, then asks. Write your answer under each
question.

## Today's code (facts, not a proposal)

| Package | Files (tests left out) |
|---|---|
| `cmd/vibe-training` | `main.go` |
| `internal/auth` | `hashcmd.go`, `limiter.go`, `password.go`, `session.go` |
| `internal/config` | `config.go` |
| `internal/llm` | `client.go`, `embed.go` |
| `internal/chat` | `actionline.go`, `hub.go`, `prompt.go`, `record.go`, `replay.go`, `service.go`, `turn.go`, `units.go`, `tools.go`, `tools_activities.go`, `tools_health.go`, `tools_memory.go`, `tools_search.go` |
| `internal/memory` | `check.go`, `splitter.go` |
| `internal/search` | `embedder.go`, `vector.go` |
| `internal/garminsync` | `convert.go`, `garmin.go`, `health.go`, `phases.go`, `record.go`, `refused.go`, `splits.go`, `window.go`, `worker.go` |
| `internal/server` | `auth.go`, `chats.go`, `chats_stream.go`, `data.go`, `memory.go`, `search.go`, `server.go`, `webapp.go` |
| `internal/store` | `store.go`, `errors.go`, `aboutme.go`, `activities.go`, `activityquery.go`, `activitytypes_migration.go`, `chats.go`, `documents.go`, `health.go`, `memories.go`, `progress.go`, `splits.go`, `synclog.go`, `syncs.go`, `migrations/` (9 SQL files) |

Routes today (`internal/server/server.go`):

- Open: `GET /healthz`, `POST /api/login`, `POST /api/logout`; `GET /api/me` behind login.
- `/api/data/...`: status, activities, activity splits, sync, stop sync, fetch year.
- `/api/chats/...`: list, start, status, get, send message, stream.
- `/api/memory/...`: list, about-me versions, put about-me, split again, put entry, delete entry.
- `/api/search/status`.

## Questions

### Q1. Which features are there?

Name the feature packages you want.

Answer: 

- internal/auth limiter + session + password ok, hashcmd needs to go. it moves to another cmd alongside main.go where. main.go doesn't have two run modes. there is a separate script that outputs the password hash. 
- internal/config can stay as it is
- internal/llm client renamed to chat. it's strange that embed is called what the endpoint is, but client which is a more generic name only does chat. 
- internal/memory rename check to validate. because these are validation rules. I see (decision 39) in comments. These comments will become stale. whole explanation should be inline. Also, can check only export one function that covers all checks? 
- internal/search embedder calls client/embed? 
- internal/chat can stay but the tools need to move. every feature should own its own tools 
- internal/store renamed to internal/db and has /migrations and generic stuff, each feature has it's own store functions to interact with the database
- internal/server ok, but each feature has its own "controller" 

I am moving away from separation by kind to separation by feature. 

#### Facts for the questions in your Q1 answer

- **"(decision 39)" comments.** 38 comments in 13 Go files point at a
  decision number instead of explaining: `memory/check.go`, 5 files in
  `server`, 6 in `chat`, `search/embedder.go`.
- **Can `check` export one function?** It exports three today: `OneLine`
  (line breaks to spaces, trim), `CheckEntry` (key, text, date; returns the
  stored date) and `CheckReason`. They are called in 3 places:
  `server/memory.go` (all three), `chat/tools_memory.go` (all three) and
  `memory/splitter.go` (`OneLine` and `CheckEntry`, no reason).
- **Does the embedder call `embed`?** Yes. `search.Embedder` takes a `Model`
  interface with one method, `Embed`, and the real one is `llm.Client.Embed`
  from `llm/embed.go`. `llm/client.go` holds `Chat` and `ForceTool`, but also
  the parts both use: the `Client` type, `New`, `ProviderError` and the HTTP
  `call`/`post`.

### Q2. Packages your Q1 answer doesn't cover

**Update:** your assignments in `2026-12-13-actions-and-data.md` (decision
10) cover this: `garminsync` is a feature; `/healthz` and `webapp.go` stay in
`server`; `cmd/vibe-training` stays, and how it wires things is Q2 in
`2026-12-13-refactor-open-questions.md`. Write "ok" or correct it.

Answer:ok

### Q3. What are the features?

Q1 goes package by package. Which feature packages will there be? For
example, the `/api/data/...` routes (status, activities, splits, sync, stop
sync, fetch year) live in `server/data.go` and use both the sync worker and
`store`: which feature are they?

Answer:
Features: 
- about-me
- chat (includes handling current chat instances!)
- memory (remember + forget)
- garmin-sync


### Q4. Where does a feature's controller live?

You said each feature has its own controller. Today they are
`server/auth.go`, `server/chats.go`, `server/chats_stream.go`,
`server/data.go`, `server/memory.go` and `server/search.go`. Where does a
controller go, and what is left in `internal/server`?

Answer: 
- server/auth.go goes to auth


### Q5. Where do the chat tools go?

**Update:** covered by your assignments in the actions doc (decision 10):
activity and health tools to `garminsync`, `remember`, `forget` and
`get_about_me_history` to `memories`, `get_chat` to `chats`, `search_past` to
`search`. Each feature has one `tools.go`. Write "ok" or correct it.

Answer: ok

### Q6. Which feature owns each table's queries?

**Update:** tables (migrations) live in `db/`; each feature has its own
queries; another feature's table is reached only through that feature's
functions. Decided so far: `documents` belongs to `history`.

Which feature owns the queries of each remaining table?

- `chats`, `messages`
- `about_me`, `memories`, `memory_archive`
- `activities`, `splits`, `health_days`, `refused_kinds`
- `sync_progress`, `sync_failures`, `sync_log`, `syncs`
- `errors`: written today by chat (model and tool errors), the embedder,
  sync and the about-me split; read by chat and about-me through joins.

Answer: 
`chats`, `messages` -> chat
`memories`, `about_me`, `memory_archive` -> memories
`activities`, `splits`, `health_days`, `refused_kinds` -> garmin-sync
- `sync_progress`, `sync_failures`, `sync_log`, `syncs` -> garmin-sync 


### Q7. The password hash program

You said `hash-password` leaves `main.go` and becomes a separate program
beside it. Is it a Go program under `cmd/`, or a script of another kind?
Note: the README (line 52) runs `go run ./cmd/vibe-training hash-password`;
the Docker image ships only the `vibe-training` binary today.

Answer: go run ./cmd/vibe-training hash-password

**Follow-up Q7b.** That is today's command: `main.go` checks for the
`hash-password` word and runs a second mode. Your Q1 answer says `main.go`
has no two run modes and the hash moves to its own program. Do you mean a new
program, run as `go run ./cmd/<name>`? If so, what name? Or does today's
command stay?

Answer: ok, different file, that hashes password. no parameter check in main.go

### Q8. Renaming `llm/client.go` to `chat`

Is it the file that is renamed, the methods, or both? `client.go` also holds
the parts `embed.go` uses (`Client`, `New`, `ProviderError`, `call`,
`post`). Where do those go?

Answer: file + methods. 

**Follow-up Q8b.** Today the methods are `Chat` and `ForceTool` on the type
`Client`; `Embed` is on the same `Client`. What are the new names: the file,
the type, the methods? And `Client`, `New`, `ProviderError`, `call` and
`post` are used by both chat and embed: where do they go?

Answer: ok. client can stay as long as it has .chat .embed and .forcetool

### Q9. `memory/check` → `validate`, as one function

Is it the file that is renamed, the functions (`CheckEntry`, `CheckReason`),
or both? If it exports one function, what does it take and return, given
that the splitter has no reason to check?

Answer: what is it used now for? 

**What it does today** (`internal/memory/check.go`):

- `OneLine(text)`: turns line breaks into spaces and trims. So an entry
  stays one line in the prompt.
- `CheckEntry(key, text, date, approx)`: key is lowercase letters, digits
  and `_`, starting with a letter, at most 40 characters; text is not empty,
  at most 300 characters; date is `YYYY-MM-DD HH:MM:SS`, `YYYY-MM-DD` or
  empty; `approx` needs a date. Returns the date as stored. The error
  message is read by the model and the page.
- `CheckReason(reason)`: one line, trimmed, at most 300 characters. Returns
  the reason as stored.

**Who calls it:**

- the edit route (`server/memory.go:266`): `OneLine`, `CheckEntry`,
  `CheckReason`;
- the `remember`/`forget` tools (`chat/tools_memory.go:121`): the same
  three;
- the about-me split (`memory/splitter.go:302`): `OneLine` and `CheckEntry`,
  no reason (the split gives none).

With that, the question stays: rename the file, the functions or both? And
one function or three?

Answer: three functions. rename to memory/validate and have the functions. 

### Q10. Decision-number comments

You want the whole explanation in the comment, not "(decision 39)". Is that
for `memory` only, or for all 38 such comments in the Go code?

Answer:for all 

### Q11. Who owns `/healthz`, login, logout and `/api/me`?

**Update:** covered by your assignments in the actions doc (decision 10):
login, logout and `/api/me` go to `auth/login.go`; `/healthz` stays in
`server`. Write "ok" or correct it.

Answer: ok
