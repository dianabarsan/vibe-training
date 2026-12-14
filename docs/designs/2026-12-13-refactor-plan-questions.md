# Refactor: questions found while planning

Reading the code to write the plan for `docs/designs/2026-12-13-refactor-design.md`
showed gaps the design doesn't answer. Each changes how a step is built.
Write your answer under each question.

## P1. Tool order

Today the model sees the tools in a fixed order: data tools, then memory
tools, then search tools (`toolSpecs`, `internal/chat/tools.go:131`). With
each feature calling `llmtools.Register` in its `init`, the order follows
Go's package start order, which depends on the import graph, not on anything
written down. Does the order the model sees matter? If it does, what decides
it?

Answer: it does not matter

## P2. A memory change saved with its tool row

When the model calls `remember` or `forget`, the tool returns the change, and
chat saves it in the same transaction as the tool's message row
(`ToolResult.Memory`, `internal/chat/tools.go:51`; `AddMessageWithMemory`,
`internal/store/memories.go:118`). So a tool result never exists without its
effect. With the memory tools in `memories` and chat importing no feature,
chat can't know what a memory change is. How does chat save a tool's change
in its own transaction?

Answer: changed (chat, 2026-12-14): `chats` imports `memories`. There is no
import cycle (`memories` never imports `chats`), the same as `chats`
importing `garminsync` (O2). The tool returns the change; chat saves the tool
row and calls a `memories` function with its own transaction, so it stays
one save, all or nothing, as today, and the memory keeps its message id.
Cost accepted: chat knows that `remember` and `forget` return a memory
change. (First answer, two separate saves, is replaced; follow-up P2b about
the message id link is no longer needed.)

Changed again (chat, 2026-12-14): keep today's behaviour (one transaction,
the memory keeps its message id), with the memory-writing SQL in chat's own
data file instead of a `memories` function. This is a known exception to
"writes go through the owner", documented in `docs/future-issues.md`, to be
figured out later.

## P3. A tool description built on each turn

`list_activities`' description ends with the stored activity types and their
counts ("running (12), strength_training (4)"), read from the database before
every model call (`catalog`, `internal/chat/tools.go:244`). The approved shape
`Tool{Spec llm.Tool; Run ...}` is built once at startup, so the description
would freeze at the types known then. How does a tool's description change
after startup?

Answer: that's fine. we should not read the database for a tool description anyway. 

## P4. Fakes in tests

Tests swap the real model client and Garmin client for fakes (for example
`chat.NewService(..., fakeModel, ...)`, `garminsync.New(db, fakeGarmin, ...)`).
With `Start(env)` building everything inside the feature from the config,
there is no place to hand in a fake. Do features keep their long `New(...)`
for tests, with `Start(env)` only for `main.go`? Or does the env carry the
clients?

Answer: we can have external services passed as DI along with the env. 


**Reply (2026-12-14).** Yes. `main.go` builds the model client and the
Garmin client once and puts them in the env; tests put fakes there. What
comes with it:

- The env's client fields need interface types. Today each feature defines
  its own (`chat.Model`, `memory.Model`, `search.Model`, `garminsync.Garmin`).
  The env lives in `llmtools`, and `garminsync` imports `llmtools` to register
  its tools, so `llmtools` can't import `garminsync` to name its `Garmin`
  type (import cycle). The interfaces the env names must live in `llmtools`
  or another package no feature owns.
- Every feature sees every client in the env, even ones it doesn't use.

Is that what you want: the env carries the model and Garmin clients?

Answer: we can have external services passed as DI along with the env. 

## P5. Waking the embedder

Until broadcast lands, `chats` and `memories` call `history` directly to wake
the embedder (O3). Waking needs the running embedder, which `history.Start`
creates. In the approved sketch `chats.Start(env, tools)` and
`memories.Start(env)` don't get it. How do they reach it?

Answer: before we add the broadcast, they can get the embedder waker as a parameter


**Reply (2026-12-14).** They can import `history` (they already do, for
`history.Add`). But importing gives the package's functions, not the running
embedder: `history.Start(env)` creates it at startup, and `Wake` is called on
that value. So `chats` and `memories` still need to reach that value. How do
they get it?

Answer: before we add the broadcast, they can get the embedder waker as a parameter

## P6. The shared test helper

A feature test builds the server with only its feature and logs in first
(decision 4). Today that helper lives in `internal/server/helpers_test.go`,
which other packages can't import (Go hides `_test.go` files). Where does the
helper go so every feature's tests can use it?

Answer: what would this helper be used for every feature? 


**Reply (2026-12-14).** Today `internal/server/helpers_test.go` and
`chats_helpers_test.go` hold, for the route tests:

- `testConfig`: a config with a known password and session secret;
- `loggedInCookie` / `findSessionCookie`: log in and return the session
  cookie, because every `/api/` route needs login;
- `do`, `post`, `dataRequest`, `decode`: send a request, read the JSON;
- `openStream`, `sseWriter`, `sseFrames`: read the chat live stream;
- fakes of each service (`fakeData`, `fakeChat`).

After the refactor each feature's route tests (`chats`, `memories`,
`garminsync`, `history`, `auth`) build the server with only their feature
(decision 4) and need the first three groups: config, login, request and
decode. The stream helpers are only for `chats`; the fakes move with their
feature. So the shared part is: build the server with one feature, log in,
send requests. Where does it go?

Answer: can these tests still stay in the server ? with a mocked feature?

Decided (chat, 2026-12-14): separation of concerns in tests. Server tests use
a fake feature to test login, routing, 404 and the open routes. Feature tests
call their own handlers directly, with no server and no login. No shared
test helper package is needed. This changes decision 4 (Q5).

## P7. The lint work on this branch

`unsloppify-attempt` carries the uncommitted `go-lint-rules` work (lint
config, test commands, prompt tests, the `webapp` rename). Mixed into the
refactor diff, it makes each refactor step harder to see. Commit it as the
first step, separately?

Answer: no, this is fine. The lint work stays uncommitted in the refactor branch (chat, 2026-12-14). 
