# Test file names that don't match what they test (2026-12-16)

Rule (`docs/guidelines/go.md`, Testing): tests for `x.go` live in `x_test.go`
(or `x_internal_test.go`); exceptions are `export_test.go`, one
`helpers_test.go` per package, and `helpers_internal_test.go`.

23 test files break it. Below: what each one tests, and where it would go
under the rule. **Nothing is moved yet.** The "Questions" section lists the
cases the rule doesn't settle.

## Clear moves (one source file under test)

| File now | Tests | Tests what | Goes to |
|---|---|---|---|
| `cmd/vibe-training/shutdown_test.go` | `TestShutdownOrder` | `runWithStore` in `main.go` | `main_test.go` |
| `chats/stream_routes_test.go` | 10 stream route tests | the stream handler in `stream.go` | `stream_test.go` |
| `chats/routes_live_test.go` | `TestStreamTwoClients` | `stream.go` | `stream_test.go` |
| | `TestLiveChatsReads` | `routes.go` | `routes_test.go` |
| | `TestEndStreams` | `EndStreams` in `feature.go` | `feature_test.go` (new) |
| `chats/chat_tools_test.go` | `get_chat` and search-turn tests | `tools.go` | `tools_test.go` |
| `chats/memory_tools_test.go` | remember/forget through chat | `memory_data.go` | `memory_data_test.go` (new) |
| ~~`db/helpers_exported_test.go`~~ | `CheckLimit`, `CountBy`, `InTx` | `db.go` | done: moved to `db_test.go` |
| `db/pieces_internal_test.go` | `ParseTime`, `FormatTime`, `ScanAll` | `db.go` | `db_internal_test.go` (new) |
| `history/pieces_failures_test.go` | 4 failure tests | `pieces.go` | `pieces_test.go` |
| `history/pieces_tx_test.go` | `TestAddRollsBackWithCaller` | `pieces.go` | `pieces_test.go` |
| `server/feature_test.go` | 7 tests of `server.New` | `server.go` | `server_test.go` |
| `memories/closed_test.go` | `TestStartWithModelSplitsSavedText` | `feature.go` | `feature_test.go` (new) |
| | `TestPutMemoryBadBody` | `routes.go` | `routes_test.go` |
| | `TestToolsReportAClosedDatabase` | `tools.go` | `tools_test.go` |

## Questions

1. **Extra helper files.** The rule allows one `helpers_test.go` per package
   (plus `helpers_internal_test.go`). These are extra:
   - chats: `routes_helpers_test.go` (237 lines), `service_helpers_test.go`
     (282), `data_helpers_internal_test.go`; `helpers_test.go` is 214.
     Merged: about 730 lines.
   - garminsync: `tools_fixtures_test.go` (453 lines of Garmin JSON),
     `tools_helpers_test.go` (205), `queries_helpers_test.go` (70),
     `queries_helpers_internal_test.go`.
   - memories: `queries_helpers_test.go`, `queries_helpers_internal_test.go`.
   Merge each package's into one helpers file, or allow more than one?
2. **Done:** `server/helpers.go` is now `utils.go` and these tests are in
   `utils_test.go` (owner: code helpers are utils, test helpers are helpers).
   Was: **`server/helpers.go`'s own tests.** `helpers_body_test.go` tests
   `ReadBody` and `InternalError` from `helpers.go`. Its matching name,
   `helpers_test.go`, is taken by the shared test helpers. Where do they go?
3. **Tests that cover many files at once.**
   - Done (owner, 2026-12-17: "move closed_queries to its function file"):
     `garminsync/closed_queries_test.go` and the new
     `activities/closed_queries_test.go` were split; each `*_test.go` now has
     a `Test<File>ReturnDatabaseErrors` for the functions in its own file.
   - Done (owner, 2026-12-17): `memories/closed_test.go` was split the same
     way; its other tests went to `tools_test.go`, `routes_test.go` and a new
     `feature_test.go`, and `splitOnlyModel` to `helpers_test.go`.
   - `db/migration_internal_test.go`: the Go migration
     (`activitytypes_migration.go`) and the SQL migrations (e.g. sync log into
     errors), which are not Go files.
   Split them per source file, or name the file after what they share?
