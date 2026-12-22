# Review: "kind" to "type" rename (ea8bf20..cecb493)

Fresh reviewer (Opus), 2026-12-17, against `docs/designs/2026-12-17-health-package-questions.md` (decided items 5–13) and `docs/plans/2026-12-17-kind-to-type.md`.

## Verified

- All five Review Focus points hold:
  - Rows survive the upgrade, and going down restores the old names.
  - Refused types still work: the row survives, and the skip and retry tests run against the new table.
  - `search_past` filters by `type`.
  - An old `kind` argument gets `bad_arguments` naming `"kind"`.
  - The Memory page shows "fact" and "coach note".
- Points 2 and 5 are covered by tests that fit together, not by one end-to-end test.
- The Go and web action lines agree.
- The migration is valid on Postgres. `type` is not reserved there.
- No shadowing, no changed values, no changed SSE names.
- `go vet`, `go test`, `make lint` and `make test-web` pass.

No critical or important findings.

## Minor

1. `internal/garminsync/health_queries_test.go:66, 84, 104, 134`: failure messages and a map key still say `RefusedKinds`.
2. `TestKindToTypeGoesDown` doesn't check that rows survive the down step. It migrates empty tables, then inserts after going down. A later Down section that rebuilds a table could lose rows without the test noticing.
3. The `IsRun` comment now reads "is a type of run", where "kind" was plain English, not the domain word.
4. On Postgres only, the renamed table keeps its primary-key constraint name `refused_kinds_pkey`. This has no effect on how it works.

## Declined to judge

- Whether tests that fit together, with no single end-to-end test, are enough for points 2 and 5.

## Owner's rulings (2026-12-17)

1. `RefusedKinds` in `health_queries_test.go`: fixed (`625d688`). Whether the migration tests and the two "old argument refused" tests keep "kind" is still open.
2. No row check on the way down: "we won't undo migrations."
3. "type of run" stays.
4. The Postgres key name is not changed and not tracked: "we have not bootstrapped postgres yet", so it has no consequences.
