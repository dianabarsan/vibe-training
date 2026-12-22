# Refactor: other open questions

Open points left after decisions 1 to 10 in
`docs/designs/2026-12-13-refactor-findings.md`. The feature list has its own
doc: `docs/designs/2026-12-13-feature-list-questions.md`. Write your answer
under each question.

## Q1. Long constructors

Today these take 4 to 10 arguments in a fixed order:

- `chat.NewService(db, ..., location, now)` (`internal/chat/service.go:73`)
- `chat.NewTools(db, location, now, ...)` (`internal/chat/tools.go:68`)
- `garminsync.New(db, garmin, counter, location, log, now)` (`internal/garminsync/worker.go:109`)
- `search.NewEmbedder(db, client, model, now)` (`internal/search/embedder.go:65`)
- `memory.NewSplitter(db, model, location, now)` (`internal/memory/splitter.go:92`)

`db`, `location` and `now` repeat in almost all of them. A new need changes
every caller and its tests. With decision 10 these move to `chats`,
`garminsync`, `history` and `memories`.

Does this bother you, and if so, what do you want a feature's constructor to
look like?

Answer: long constructors are ok and seem to be a go thing, not a code smell. is that right? 

## Q2. `main.go` wiring

`runWithStore` (`cmd/vibe-training/main.go:69`) opens the database, then builds
the worker, model, splitter, embedder, chats, memory and data sources by hand,
in order, and passes them to `newHTTPServer`. Helpers `newChats`,
`newHTTPServer`, `newWorker` and `newModel` sit beside it.

After decision 4 (one list of features), what do you want `main.go` to do,
and what should it not do?

Answer: it can still do these things, but with as little package detail going into the constructors as possible. i want this file to be pretty lean. 

## Q3. Design doc and steps

The decisions so far live in the findings doc. Our way of working is: design
doc, your approval, a plan, then code. You also said the refactor goes one
step at a time so you can see each change.

How do you want the design doc and the steps handled for this refactor?

Answer: yes, create design doc and implementation steps. 

## Q4. Branch

`go-lint-rules` has no commits yet for the lint work, the test commands, the
prompt test change and the `spa` → `webapp` rename. Its re-review
(`/code-review high`) hasn't run. The refactor has no branch.

What do you want done with `go-lint-rules`, and where does the refactor work
go?

Answer: create a new branch: unsloppify-attempt and move the go-lint-rule changes there. 

