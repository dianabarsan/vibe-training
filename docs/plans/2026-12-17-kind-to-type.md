# "kind" to "type" Rename Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (the owner chose native) to implement this plan task by task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the word "kind" with "type" in the whole codebase: database columns, Go names, JSON fields, tool arguments, log keys, comments, the web app and the docs. This happens before the health move.

**Architecture:** One new goose SQL migration renames the five `kind` columns, the `refused_kinds` table and the `documents_kind_date` index. Then the Go names, then the wire names (JSON and tool arguments) together with the web app, so the app works after every commit.

**Tech Stack:** Go, SQLite with goose migrations, React and TypeScript (Vite, Vitest).

**Spec:** `docs/designs/2026-12-17-health-package-questions.md`, decided points 5–13.

## Global Constraints

- "everything that says "kind" should be "type"": every identifier, column, JSON field, tool argument, log key, error text and comment.
- Keep "type" wherever the language allows it. Where Go forbids `type` (variables, parameters), use `<thing>Type`, such as `healthType`.
- The table `refused_kinds` becomes `refused_health_types`, through a new migration.
- The web app is renamed in the same work.
- Saved chats are not migrated. Tool calls saved before the rename keep `kind`.
- Values do not change: `daily`, `sleep`, `hrv`, `vo2max`, `fact`, `coach_note`, `user_message`, `model_reply`, `memory_archive`, and sync item names such as `sleep:2026-01-01`. None of them contains the word "kind".
- Standard SQL only, so the migration must also run on Postgres: `ALTER TABLE … RENAME COLUMN`, `ALTER TABLE … RENAME TO`, `DROP INDEX` and `CREATE INDEX`.
- Old migration files (`00001`–`00010`, including the file name `00003_refused_kinds.sql`) are not edited. They are history.
- Coverage gate: 95% per package. `make lint` must report 0 issues.

## Names

| Old | New |
|---|---|
| columns `health_days.kind`, `refused_kinds.kind`, `memories.kind`, `memory_archive.kind`, `documents.kind` | `… .type` |
| table `refused_kinds` | `refused_health_types` |
| index `documents_kind_date` | `documents_type_date` |
| `KindDaily`, `KindSleep`, `KindHRV`, `KindVO2Max`, `healthKinds` | `TypeDaily`, `TypeSleep`, `TypeHRV`, `TypeVO2Max`, `healthTypes` |
| `RefusedKinds`, `kindItem` | `RefusedHealthTypes`, `healthTypeItem` |
| `memories.KindFact`, `KindCoachNote`, `Memory.Kind` | `TypeFact`, `TypeCoachNote`, `Memory.Type` |
| `history.Kind*` (`KindUserMessage`, `KindModelReply`, `KindMemoryArchive`), document `Kind` fields | `Type*`, `Type` |
| `chats.Event.Kind`, comment "Event kinds" | `Event.Type`, "Event types" |
| `activities.runWalkKinds` | `runWalkTypes` |
| Go locals and parameters named `kind` | `healthType` (garminsync), `memoryType` (memories, chats memory code), `documentType` (history, search, chats data, formatters), `stepType` (activities' split steps) |
| test names containing `Kind` (15) | same with `Type` |
| JSON `kind` (memory routes, `remember`, `search_past` arguments and hits), log key `"kind"` | `type` |
| web `Kind`, `kinds`, `isKind`, `entry.kind`, `Shown.kind`, `stringArg(args, "kind")` | `MemoryType`, `memoryTypes`, `isMemoryType`, `entry.type`, `Shown.type`, `stringArg(args, "type")` |

## Review Focus

1. An existing database with rows in all five tables keeps every row and value after the upgrade. Going down restores the old names. Pinned in Task 1.
2. A refused health type stored before the upgrade is still skipped and retried by the sync afterwards. Pinned in Task 1 (the row survives in `refused_health_types`) and by the existing retry tests once they read the new table.
3. `search_past` with `type` still filters by document type. Pinned in Task 3.
4. A model that sends the old `kind` argument gets `bad_arguments` naming the unknown field, not a silent unfiltered search or a memory without a type. Pinned in Task 3.
5. The Memory page shows "fact" or "coach note" for entries read from the server after the rename. Pinned in Task 3 (web test).

---

### Task 1: Migration and SQL

**Files:**
- Create: `internal/db/migrations/00011_kind_to_type.sql`
- Modify: every SQL string that names a `kind` column or `refused_kinds`: `internal/garminsync/health_queries.go`, `internal/memories/memories_queries.go`, `internal/memories/aboutme_queries.go` (if it names `kind`), `internal/history/pieces.go`, `internal/search/queries.go`, and the test files that write or read those columns.
- Test: `internal/db/migration_internal_test.go`

**Interfaces:**
- Produces: the columns, table and index in the Names table. Go names stay the same in this task.

- [ ] **Step 1: Write the failing test** `TestMigrationRenamesKindToType` in `migration_internal_test.go`:
  - `openAtVersion(t, 10)`;
  - insert one row each into `health_days (kind='sleep')`, `refused_kinds (kind='hrv')`, `memories (kind='fact')`, `memory_archive (kind='coach_note')` and `documents (kind='user_message')`;
  - `migrate`;
  - for each table, `SELECT type FROM <table>` returns the inserted value, with `refused_health_types` in place of `refused_kinds`;
  - `SELECT kind FROM documents` fails;
  - `SELECT name FROM sqlite_master WHERE type='index' AND name='documents_type_date'` finds one row, and `documents_kind_date` finds none.

  Add to `TestMigrationGoesDown`, or add `TestKindToTypeGoesDown`: going down to 10 restores `refused_kinds.kind` and `documents_kind_date`.
- [ ] **Step 2: Run** `go test ./internal/db/ -run 'KindToType|RenamesKind'`. Expected: FAIL (no such column: type).
- [ ] **Step 3: Write `00011_kind_to_type.sql`.**
  - Up: the five `RENAME COLUMN kind TO type`, `refused_kinds RENAME TO refused_health_types`, `DROP INDEX documents_kind_date`, `CREATE INDEX documents_type_date ON documents (type, date)`.
  - Down: the reverse.
  - The header comment says why.
- [ ] **Step 4: Run** `go test ./internal/db/`. Expected: PASS.
- [ ] **Step 5: Change every SQL string** (code and tests) to the new names. Use `grep -rn "kind\b\|refused_kinds" --include='*.go' internal`.
- [ ] **Step 6: Run** `make test-go`. Expected: all pass.
- [ ] **Step 7: Commit** `refactor: rename kind columns to type`.

### Task 2: Go names

**Files:** every `.go` file in the inventory: `garminsync`, `memories`, `history`, `search`, `chats`, `formatters`, `activities` and their tests.

**Interfaces:**
- Consumes: Task 1's columns.
- Produces: the Go names in the Names table. JSON tags, tool argument names and log keys stay `kind` in this task.

- [ ] **Step 1: Rename** the exported and unexported identifiers, locals, parameters, test names and comments, as the Names table says. Use `gopls rename` or careful sed per package. Leave `json:"kind"`, tool schema property names, the `"kind"` log key and the strings `"kind"` passed to `stringArg` unchanged.
- [ ] **Step 2: Run** `go vet ./... && make test-go && make lint`. Expected: all pass, 0 issues.
- [ ] **Step 3: Run** `grep -rniw "kind\w*\|\w*kinds" --include='*.go' internal cmd`. Expected: only the wire names left for Task 3, and none in `internal/db/migrations` code beyond the old files.
- [ ] **Step 4: Commit** `refactor: rename kind to type in Go names`.

### Task 3: Wire names and the web app

**Files:**
- Modify: `internal/memories/tools.go` (schema property, `rememberArguments` tag, error text "type must be fact or coach_note"), `internal/memories/routes.go` and the memory JSON structs, `internal/search/tools.go` (schema, `searchArguments`, `searchHit`, error text "type %q is not user_message, model_reply or memory_archive"), `internal/formatters/actionline.go` (`stringArg(args, "type")` for `search_past`), the log key `"kind"` in `internal/garminsync/health.go`, `web/src/api/memory.ts`, `web/src/features/memory/ChatEntryItem.tsx`, `web/src/features/chat/rowText.ts`, `web/src/features/chat/ChatPage.tsx`, comments in `web/src/api/data.ts`, and their tests.
- Test: `internal/search/tools_test.go`, `internal/memories/tools_test.go`, `internal/formatters/actionline_test.go`, `web/src/api/memory.test.ts`, `web/src/features/chat/rowText.test.ts`.

**Interfaces:**
- Consumes: Task 2's Go names.
- Produces: tool arguments `remember {type}` and `search_past {type}`; memory route JSON `{type}`; search hit JSON `{type}`.

- [ ] **Step 1: Write the failing tests:**
  - `TestSearchPastFiltersByType`: `search_past` with `{"query":…, "type":"memory_archive"}` returns only memory-archive hits, each with `"type"` in its JSON.
  - `TestSearchPastRejectsKindArgument`: `{"query":"x","kind":"fact"}` returns `ErrCode == "bad_arguments"`, and the message names `kind`.
  - `TestRememberRejectsKindArgument`: the same for `remember`.
  - The action line test for `search_past` reads `type`.
  - Web: `parseMemory` accepts `{type: "fact"}` and rejects `{kind: "fact"}`; `ChatEntryItem` shows the coach-note label for `type: "coach_note"`; `rowText` shows the `search_past` type.
- [ ] **Step 2: Run** `make test-go` and `make test-web`. Expected: the new tests FAIL.
- [ ] **Step 3: Rename the wire names** as listed under Files. Change the tool descriptions that say "kind" to "type".
- [ ] **Step 4: Run** `make test` and `make lint`. Expected: all pass, 0 issues.
- [ ] **Step 5: Run** `grep -rniw "kind\w*\|\w*kinds" --include='*.go' --include='*.ts' --include='*.tsx' internal cmd web/src | grep -v "migrations/000\(0[1-9]\|10\)_"`. Expected: no lines.
- [ ] **Step 6: Smoke run:** build, start on 47813 with a scratch database, log in, `PUT /api/memory/me`, then `GET /api/memory`. Expected: the JSON has `type`. Stop the server by its pid.
- [ ] **Step 7: Commit** `refactor: rename kind to type in JSON, tools and the web app`.

### Task 4: Docs

**Files:** `docs/architecture-map.md` (columns, table, routes), `docs/guidelines/go.md:113` ("subject first, then type"), `CLAUDE.md` (the `garminsync` line names the tables), `README.md` if it names a column.

- [ ] **Step 1: Update** every "kind" in these files. Run `grep -rniw "kind\w*\|\w*kinds" docs/architecture-map.md docs/guidelines CLAUDE.md README.md`. Expected: no lines.
- [ ] **Step 2: Commit** `docs: kind is now type`.
