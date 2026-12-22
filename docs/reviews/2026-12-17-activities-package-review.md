# Review: activities package (91d5e48..0295266)

Fresh reviewer (Opus), 2026-12-17, against `docs/designs/2026-12-17-activities-package-questions.md` and `docs/plans/2026-12-17-activities-package.md`.

## Verified

- All five Review Focus points hold, and each test fails when its behaviour is broken (the reviewer mutated the code to check):
  - given-up runs count toward the "tried + 1" limit;
  - a changed run gets its splits again;
  - a deleted run loses its `splits:<id>` row;
  - Garmin errors still go through `syncRun.failed`;
  - every old route except `/api/data/status` is still served behind the login check.
- Nothing was lost in the move:
  - the `savedActivities` and `savedSplits` counters still work;
  - tool order is unchanged;
  - shutdown order is unchanged;
  - the checks of the 7 removed tests are covered by the new ones.
- `activities` does not import `garminsync`.
- `go test ./...`, `go vet`, `-race` and `make lint` all pass.

## Important

1. **`internal/activities/closed_queries_test.go` has no `closed_queries.go`.** This breaks the test-file-name rule in go.md. garminsync already had a file like this; this change copied it into `activities`. For the owner to decide: list it as an exception in go.md, or move each case next to its function's file.

## Minor

2. **`internal/activities/splits.go:57-58` comment is wrong.** It still says `RunsNeedingSplits` leaves out runs with skipped split failures. The query no longer reads `sync_failures`.
3. **`internal/activities/helpers_test.go:414,417` comments are stale.** They say "garminsync's tools" where they mean activities' tools.
4. **Old function names remain in tests:**
   - failure messages still say `UpsertActivity` and `LatestActivities`, for example in `activities/helpers_test.go`, `chats/helpers_test.go` and `garminsync/helpers_test.go`;
   - test names still use the old names: `TestUpsertActivity*`, `TestLatestActivitiesNewestFirst`, `TestDeleteActivitiesNotInFailuresAreReported`, `TestActivityCounts`.
5. **The accepted two-write risk (decision 10) is wider than its wording says.**
   - Each activity is written in its own transaction, but the failures are cleared only after the whole chunk.
   - If a later activity hits a database error, or a Stop arrives mid-chunk, the clearing is skipped. Changed runs that were already written keep their give-up count.
   - A run that had reached the limit then never gets its splits again.
   - Possible fix: `ReplaceBetween` returns the IDs it touched so far together with its error, and the sync clears them before returning.

## Declined to judge

- Whether names like `activities_queries_internal_test.go` fit the owner's intent. They match the rule's pattern.
- A run cleared in a later pass of the same sync stays in `run.tried`. The reviewer could not build a real case where this matters.
