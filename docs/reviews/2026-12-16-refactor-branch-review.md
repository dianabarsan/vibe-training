# Refactor branch review (2026-12-16)

A fresh reviewer read the whole `unsloppify-attempt` branch, `e98914b..5cb7685`
(Tasks 1–14). It ran `go vet`, `go test ./...`, `go test -race ./...` and
`golangci-lint run`; all pass, and every `internal/` package is at 95.3%
coverage or more.

## Findings

1. **Important: the chat system prompt changed.** `internal/chats/prompt.go:13-14`.
   Commit 583305c added two lines to `promptTemplate`:
   "Respond terse like smart caveman. All technical substance stay. Only fluff die."
   and "Reader pays per token on small screen. Every word earns its place. Every
   fact survives." No plan task, decision or test mentions them. Every chat turn
   now sends this style rule, so the coach's replies change for every owner.
   Likely the caveman chat style for Claude's own messages leaking into the
   product. Confirmed: the lines are not on `main`.
   **Resolved, not a bug:** the owner added these lines on purpose, wanting the
   coach to answer in caveman style (2026-12-16). They stay.
2. **Minor: the about-me split prompt text changed.** `internal/memories/splitter.go:70`.
   The `date:` rule was wrapped for line length, so "Set approx true …" now
   starts a new, indented line where there was a space. Text sent to the model;
   low effect.
3. **Minor: comments that are now wrong.**
   - `internal/db/db.go:1` says `// Package store`.
   - `internal/chats/service.go:48` says `*history.Embedder` satisfies `Waker`; it is `*history.Waker`.
   - `internal/chats/tools.go:182` names `toolError`, now `*llmtools.Error`.
4. **Minor: `TestWakeNeverBlocks` checks too little.** `internal/history/waker_test.go:11`.
   It fails only by hanging; it doesn't check a wake is delivered or kept while
   the embedder is busy.

## Decision log

The reviewer agrees with every entry. One is now inaccurate: Task 2 said each
feature's own `Model` interface would switch to `llmconnector.Model`; instead
each `Start` takes `llmconnector.Model` and passes it to the feature's own
interface.

## Declined to judge

- Background workers now run on their own context and stop after the HTTP
  server drains (up to 10s), so a running Garmin sync keeps going during the
  drain. Before, the sync stopped on the signal. Matches the plan's shutdown order.
- The memory routes no longer fall back to UTC when `cfg.Location` is nil; only
  a hand-built config could hit it.
- `docs/guidelines/go.md:8` still lists `store` and `llm` (Task 15 updates it).
- 22 test files have no matching source file (the old tree had 5), against
  go.md's "test files match the file they test" rule.

## Checked and fine

Routes (same set except the agreed `/api/history/status`), tool definitions
(identical except the agreed type-list removal, P3), every SQL literal and
transaction, migrations (byte-identical), workers and shutdown order, wiring in
`main.go`, package boundaries, no lost tests (23 renamed tests traced to their
successors), README, CLAUDE.md and architecture map.

## Owner's answers (2026-12-16)

- 2: code line length must not change what the model gets. Fixed: the date
  rule is one line again, `splitPrompt` is exempt from `lll`, and
  `TestSplitPromptDateRuleIsOneLine` pins it. Rule added to `docs/guidelines/go.md`.
- 3: fixed the three comments.
- 4: fixed: `TestWakeNeverBlocks` now fails on a blocking Wake (synctest
  deadlock) and checks exactly one wake is kept. Delivery to the embedder is
  checked by `TestFailureLeavesPendingAndRecords`'s wake-and-retry step.
- Shutdown timing (sync runs during the drain): fine, not important.
- Test file names: check that every test file's name matches what it tests;
  very important.
- Time zone fallback: not a worry for now.
- `docs/guidelines/go.md` layout: done in Task 15.
