# Refactor: open points after Task 15 (2026-12-16)

Every point still waiting for the owner after the refactor plan's 15 tasks.
Nothing here is decided.

## 1. Test file names

Details and the full list: `docs/reviews/2026-12-16-test-file-names.md`.
The owner said it is very important that test file names match what they
test. 23 files break the rule; most have a clear new home. Three questions
are open there:

1. ~~Extra helper files~~ **Done (2026-12-16):** owner: "merge all test
   helpers in one file". Each package now has one `helpers_test.go` (plus
   `helpers_internal_test.go` for internal tests, which can't share it).
2. ~~Tests of `server/helpers.go`~~ **Done (2026-12-16):** owner: code
   helpers are `utils`, test helpers stay `helpers`. `server/helpers.go` is
   now `utils.go`, its tests `utils_test.go`; rule in `docs/guidelines/go.md`.
3. Tests that cover many files at once (closed-database tests over every
   query file, the migration tests): split per source file, or name the file
   after what they share?

## 2. Decision log entry for Task 2 is out of date

`docs/decision-log.md`, Task 2: it says each feature's own `Model` interface
would switch to `llmconnector.Model`. Instead each `Start` takes
`llmconnector.Model` and passes it to the feature's own small interface. Fix
the entry to say what was built, or change the code to match the entry?

## 3. The plan's final steps

- The whole-branch review ran (`docs/reviews/2026-12-16-refactor-branch-review.md`).
  `docs/guidelines/review.md` also asks for `/code-review high` on the whole
  stage. Run it now, after the test file names, or not at all?
- The plan ends with finishing the branch (merge or pull request). When?
- The manual check from Task 14 needs a browser and real keys: log in at
  http://localhost:47813, start a chat, open the Data and Memory pages.

## 4. Claude's calls during Task 15 (in the decision log)

- One `time.Now()` stays in `internal/`: the stream's write deadline, which
  must use the real clock. The plan's grep check reports it.
- `GET /api/chats/status` was described in the architecture map as "is a turn
  running"; it answers whether a model is set up. The map now says so.
- New "Packages" section in `docs/architecture-map.md` and "Adding a feature"
  in `docs/guidelines/go.md`, written by Claude.
