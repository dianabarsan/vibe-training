# Health package: questions

Goal (owner, 2026-12-17): move the health code out of `internal/garminsync` into `internal/health`, which `garminsync` imports. `health` cannot import `garminsync`.

## Already decided

These come from `docs/designs/2026-12-17-activities-package-questions.md`.

- The package is `internal/health` (decision 2).
- Each package does one thing (decision 0). `garminsync` only syncs.
- `health` registers its own tools (decision 6). Each package with tools keeps its own small tools struct (decision 8).
- Everything about failures to sync stays in the sync (decision 17). This covers the refused health kinds (the `refused_kinds` table, `RefusedKinds`, `SetRefusedFrom`, `RefuseFrom`, `ClearRefused`) and their retry (`retry_refused.go`).
- `garminsync` serves `GET /api/data/health-count` until health is designed (decision 19).

## What the health code is today

**`health.go` (the sync's health phase):**
- `healthChunk` skips a refused kind and fetches the chunk. On `ErrForbidden` it refuses the kind; on another Garmin error it calls `failed`. It upserts each day, then clears the chunk's failure.
- `fetchHealth` picks the Garmin call for each kind: `Dailies`, `Sleep`, `HRV`, `VO2Max`.
- `healthDays` and `vo2MaxDate` find the day of each Garmin entry.
- `healthKinds` is the list of kinds, in order. The sync loops over it in `sync.go:107` and `worker.go:155`.

**`health_queries.go`:**
- The `health_days` table: `UpsertHealthDay`, `HealthDayCounts`, `HealthDays`.
- The `Kind*` names.
- The four refused-kind functions on `refused_kinds` (the sync's, by decision 17).

**`health_tools.go`:** `get_sleep`, `get_daily`, `get_hrv` and `get_vo2max`, with their field tables, `rangeParameters` (in `tools.go`) and `rangeArguments`.

**Routes:** `GET /api/data/health-count` (in garminsync for now).

**Users outside garminsync:** none.

## Decided (owner, 2026-12-17)

1. **Health follows the same split as activities** *(not confirmed: the owner's "yes, correct" was written under question 2; asked on 2026-12-17 whether it also answers question 1, no answer yet).* These move to `health`:
   - `FetchDays(kind)` and the day storing;
   - `HealthDays`, `HealthDayCounts`, the `Kind*` names and the kind list;
   - the four tools and `GET /api/data/health-count`.

   `healthChunk`, the `ErrForbidden` check and all refused-kind code stay in `garminsync`.
2. **The refused-kind functions move to a `garminsync` file**, because refusing is about the sync. The file's name is still open (question 5).
3. **The sync reads the kind list from `health`.**
4. **Test helpers are copied** for the `health` tests, as for activities.
5. **The table `refused_kinds` is renamed `refused_health_types`** (owner, 2026-12-17), through a new migration.
6. **"type", not "kind"** (owner, 2026-12-17: "everything that says "kind" should be "type"").
7. **Everything in the health and sync code listed under question 7 changes from "kind" to "type".** This covers columns, names, parameters, the JSON field and the item names.
8. **"kind" becomes "type" in the whole codebase** (owner, 2026-12-17: "yes, i don't like kind"). This includes memories, history, search, chats, formatters, the migrations' columns (through new migrations) and the web app.
9. **Names:** "type" is kept wherever the language allows it. Where Go forbids `type` (variables, parameters), the name is `<thing>Type`, such as `healthType` (owner, 2026-12-17: "use "<thing>Type"").
10. **The web app is renamed too**, in the same work (owner, 2026-12-17).
11. **The rename is done before the health move** (owner, 2026-12-17).
12. **The refused-type functions go in a `garminsync` file named for `refused_health_types`** (owner, 2026-12-17). Because the functions hold SQL, the file is `refused_health_types_queries.go`, by the go.md naming rule (Claude's reading; see the decision log).
13. **Saved chats are not migrated** (owner, 2026-12-17: "There are not so many chats. we can skip these and take the fall."). Tool calls saved before the rename keep `kind`. Their action lines lose the kind, and the model sees `kind` in old history.

## Questions

### 1. Same split as activities?

For activities we did the following:
- Fetching from Garmin and storing moved into the package. Its fetch returns Garmin's error unchanged, so the sync still handles throttling, rejected keys and retries.
- The sync kept its phases and its failure bookkeeping.
- The tools and the count route moved into the package.

Does health follow the same split? If yes:
- `FetchDays(kind)`, the day storing, `HealthDays`, `HealthDayCounts`, the `Kind*` names, the kind list, the four tools and `GET /api/data/health-count` move to `health`;
- `healthChunk`, the `ErrForbidden` check and all refused-kind code stay in `garminsync`.

A: health follows the split. 

### 2. Where do the refused-kind functions go?

Decision 17 keeps them in the sync. They sit in `health_queries.go` today, next to `health_days`. Which `garminsync` file should hold them? (`retry_refused_queries.go`, following the subject-first rule?)

A: yes, correct. refused is related to sync, so those move to sync. also refuse_kinds covers only health? it's not a suggestive name. 

### 3. The kind list

`healthKinds` sets which kinds the sync fetches, and in what order. If `health` owns the kinds, the sync reads the list from `health`. Is that right, or does the sync keep its own list?

sync reads from health. 

### 4. Test helpers

Copy what the `health` tests need, as for activities?

yes

### 5. The refused-kinds table and file names

`refused_kinds` holds only health kinds (daily, sleep, hrv, vo2max). Migration `00003_refused_kinds.sql` says: "Health kinds Garmin refused (HTTP 403), with the first day whose data is still to fetch once Garmin provides the kind again". Activities are never refused; a 403 on activities is recorded as an ordinary failure.

The owner finds the name `refused_kinds` unclear. What should the table be called, and what should the `garminsync` file holding its functions be called? Renaming the table needs a new migration (`ALTER TABLE … RENAME TO …`).

Owner, 2026-12-17: "kind is also an adjective and is confusing. prefer "type" or "kind"". The owner named the table with "type".

### 6. "type" or "kind"?

Which word does the owner prefer: "type" or "kind"? The message says both.

Keep "type", if go prevents it, use a more descriptive name "healthType" for example. 

### 7. How far does the word change go?

If the answer to question 6 is "type", does the change go beyond the table? Things named with "kind" today:
- the `kind` column in `health_days` and `refused_kinds`;
- `KindDaily`, `KindSleep`, `KindHRV` and `KindVO2Max`, and `healthKinds`;
- `RefusedKinds` and the `kind` parameters and variables;
- the `markAvailable(kind)` and `markUnavailable(kind)` calls;
- the `unavailable` field of `GET /api/data/sync-status`;
- the item names in `sync_failures`, such as `sleep:2026-01-01`.

everywhere. no more "kind"

### 8. File name

What is the name of the `garminsync` file that holds the refused-type functions?

"refused_health_types" 

### 9. "kind" outside health and sync

"kind" is also used outside health and sync (files that mention it, by folder):
- `internal/memories` (12): `Memory.Kind`, `KindFact`, `KindCoachNote`, the `kind` column of `memories`;
- `internal/history` (5) and `internal/search` (5): the kind of each `documents` row, such as `KindMemoryArchive`;
- `internal/chats` (10), `internal/formatters` (2), `internal/activities` (2), `internal/garminconnector` (1), `internal/db` (1) and five migrations;
- the web app: `web/src/api` (3), `features/chat` (3), `features/memory` (2), `features/data` (1).

Does "everything" include these, or only health and sync?

everything. we do not use "kind" at all. it's not a clear word. 

### 10. Go does not allow `type` as a name

In Go, `type` is a reserved word, so a variable or parameter cannot be called `type`. There are 28 places in the Go code with a variable or parameter named `kind` (`func … (kind string)`, `for _, kind := range …`). These need some other name containing "type". What do we call them?

Related points:
- **SQL:** a column named `type` works in SQLite (it is not reserved), and `activities` already has `type_key`.
- **Web app:** memory JSON sends `kind` (`web/src/api/memory.ts`). Renaming it breaks the Memory page unless the web app changes too. The earlier "ignore UI changes for now" ruling was made for the Data page.
- **Order:** the rename can be done before or after the health move.

use "<thing>Type"

### 11. Saved chats that use "kind"

Two tools take a `kind` argument that the model fills in: `remember` (fact or coach_note) and `search_past` (user_message, model_reply or memory_archive). Each saved chat keeps the arguments of its tool calls. The chat screen builds its action line from them: `formatters/actionline.go` reads `kind` for `search_past`.

After the rename:
- tool calls saved before it still say `kind`, so their action lines lose the kind;
- the model still sees `kind` in the old calls of a chat's history;
- `actionline.go` already reads a `type` argument (`list_activities`), so a `search_past` call would also show its type in that slot.

What should happen to the saved tool calls?

There are not so many chats. we can skip these and take the fall. 