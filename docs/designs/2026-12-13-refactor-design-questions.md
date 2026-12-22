# Refactor: questions before the design doc

Decisions 1 to 12 in `docs/designs/2026-12-13-refactor-findings.md` cover most
of the design. These points are still open, and a builder would have to guess
them. Write your answer under each question.

## D1. What does every feature export?

Decision 4: every feature looks the same to the server and hands it
`"METHOD /path"` → handler pairs. Features also have other things today:

- LLM tools (decision 1: one `tools.go` per feature, chat runs the tools it
  is given);
- a live stream to end on shutdown (decision 6, only `chats` today);
- a background job started and stopped with the app: the sync worker
  (`garminsync`), the about-me split (`memories`), the embedding rounds
  (`history`). Today `main.go` starts and stops each by hand
  (`cmd/vibe-training/main.go:86-104`).

What is the one shape every feature has, and which of these are part of it?

Answer: tools, stream, worker. as little done in main.go as possible. the call should be like thing.start(very few parameters). everything is built within the feature. 

## D2. How do the tools reach chat?

Chat runs the tools it is given and doesn't import the features (decision 1).
Who collects each feature's tools and hands them to chat?

Answer: can we have llm-tools, a new package where every feature registers their tools? 

## D3. Where does the shared tool structure live?

Decision 1: one shared file holds how a tool is described and run. Each
feature's `tools.go` uses it, and so does chat. If it lives in `chats`, every
feature with tools imports `chats`. Today `llm.Tool` (`internal/llm/client.go:48`)
is the description the model gets. In which package does the shared tool
structure go?

Answer:  llm-tools 

## D4. Features without routes

`errors` has no routes and no tools, only a table and functions others call.
`search` has a tool but no routes. Is a feature without routes still in the
server's list?

Answer: features without routes don't go to server list. search doesn't have a route?

## D5a. Helper package name

The helper package for `writeJSON`, `writeError` and body limits (server
plug-in Q6): what name?

Answer: /server/helpers.go 

## D5b. Search status path

`/api/search/status` now belongs to `history`. Does the path stay the same?

Answer: api/history/status

## D5c. `formatters` name

`formatters/` holds `units.go` (km and pace formats) and action lines. Is
`formatters` the name?

Answer: formatters is the name

## D6. Behaviour during the refactor

Is the refactor meant to change nothing the user sees (same routes, same
answers, same web app), with the only behaviour change being decision 9 (the
embedding round)? Decisions 7 and 8 (broadcast instead of the waker and the
hub) are inside the refactor or a separate step?

Answer: what the user sees now doesn't matter, routes can change. broadcast is in next step. 

## D7. `search` and `chats`

Decision 10 says `search` imports `history` and `chats`. With "reads may
join", `search_past` can join `messages` in its own SQL, as today, without
calling `chats`. Does `search` still import `chats`?

Answer: no, search just joins chats

## Follow-ups

### F1. Tools package name and how features register

Go package names can't hold a `-`, so `llm-tools` would be `llmtools` (or
another name). And "every feature registers its tools": who calls the
register step, and when? `main.go` at startup, or each feature by itself
(Go's `init`, the way `net/http/pprof` adds its routes)?

Answer:Go's `init`, the way `net/http/pprof` adds its routes. the go way :) 

### F2. "Very few parameters"

A feature needs things from outside: the database, the model client, the time
zone, the clock, and some need more (Garmin key, embedding model). Which of
these does `thing.Start(...)` take, and where does the feature get the rest?

Answer: don't pass garmin key and model, pass an env that the package can read from. the database can be a param. the clock needs to be passed? 

### F3. Helpers in `server`, and the feature list

With helpers in `internal/server/helpers.go`, every feature imports
`server`. So `server` must not import any feature, or Go refuses to build.
That fits if `main.go` builds the list and hands it to `server.New`. Is the
list built in `main.go`?

Answer: list can be built in main.go


### F4. Tools registered in `init` need the database

`init` runs before `main`, so before the database is opened and the config
is read. A tool registered there can't hold the database or the config. Today
each tool handler uses `tools.store`, the time zone and the clock
(`internal/chat/tools.go`). How does a tool registered in `init` reach the
database and config when it runs?

Answer: i need you to offer some options for this

**Options (you asked, 2026-12-13).** The problem: tools need the database and
config, which exist only after `main` starts, but `init` runs before that.

- **A. Register a builder in `init`, build at startup.** Each feature's
  `init` calls `llmtools.Register(func(env llmtools.Env) []llmtools.Tool)`.
  At startup, after the database opens, one call builds every feature's
  tools from `env` (database, config, clock) and hands them to chat.
  - For: tools hold what they need; a test builds tools with its own
    database; keeps your `init` choice.
  - Against: two phases to learn (register, then build); a builder that is
    never built does nothing, quietly.
- **B. Pass the env to every call.** `init` registers the tools directly;
  their handler takes `(ctx, env, chatID, args)`; chat holds `env` and passes
  it on each call.
  - For: one phase; registration is plain.
  - Against: every tool gets everything in `env`, which tends to grow into a
    grab bag; chat must carry an `env` it doesn't use itself.
- **C. Package variables set by `Start`.** `init` registers the tools; each
  feature's `Start(db, cfg)` sets package-level variables the handlers read.
  - For: shortest code.
  - Against: global state; tests can't run in parallel with different
    databases; a tool called before `Start` crashes on a nil database.
- **D. No `init`: each feature's `Start` registers its tools.** `Start`
  already has the database and config, so it registers tools that hold them.
  - For: one phase, no globals in the handlers.
  - Against: drops your `init` choice (F1); chat must start after every
    feature has registered, so the order in `main.go` matters.

**My pick: A.** It keeps `init` as you chose, tools still hold their own
database and config, and tests stay independent. B is close behind if you
want one phase; C trades test safety for a few lines.

Answer: A (chat, 2026-12-13).

### F5. The clock

You asked whether the clock needs to be passed. Today it is passed (`now
func() time.Time`) so tests can fix "now": 13 test files set their own time,
for example to check "today", "this week" or how old a sync is. In the app it
is always `time.Now`. Do you want the clock passed, or not?

Answer: if it's the only way we can have tests, then ok. 

**It isn't the only way.** Ways to let tests fix "now":

- **A. Pass the clock, as today** (`now func() time.Time` in constructors).
  - For: explicit; tests set any date.
  - Against: one more parameter everywhere.
- **B. Clock in the env/config handed to `Start`** (a field that is
  `time.Now` in the app, a fixed time in tests).
  - For: no extra parameter, fits F2 (`Start` takes the database and the
    env); tests set any date.
  - Against: the config holds something that isn't configuration.
- **C. Package variable** `var now = time.Now`, swapped in tests through
  `export_test.go`.
  - For: no parameter at all.
  - Against: global state; tests that swap it can't run in parallel and can
    leak a fake time into other tests.
- **D. `testing/synctest`** (Go 1.25+, we're on 1.27). Inside a test bubble
  `time.Now` is fake, with no parameter in the code.
  - For: no clock in the code at all.
  - Against: the fake time always starts at 2000-01-01 00:00 UTC, so tests
    can't pick a date (tests about "this week" or a given year must be
    rewritten around that); tests using real network sockets
    (`httptest`) don't fit well inside a bubble.

**My pick: B.** It matches your "few parameters" goal and keeps tests able
to pick any date.

Answer: B (chat, 2026-12-13).

### F6. Tools package name

`llm-tools` can't be a Go package name. What name?

Answer: llmtools
