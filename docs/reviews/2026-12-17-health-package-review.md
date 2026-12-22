# Review: health package (6ca1dca..f6718bb)

Fresh reviewer (Opus), 2026-12-17, against `docs/designs/2026-12-17-health-package-questions.md` and `docs/plans/2026-12-17-health-package.md`.

## Verified

- All five Review Focus points hold:
  - Garmin errors still reach the sync: a 403 marks the type unavailable, and other errors go through `run.failed`.
  - Refused types are still skipped and retried.
  - The four tools are byte-identical, and they appear in the same order. The reviewer checked the start-up order with `GODEBUG=inittrace=1`.
  - `health-count` gives 401 without a login, and 200 `{"health":{}}` after one.
  - An unknown type is still refused when storing.
- `health` does not import `garminsync`.
- Every old test still exists or was renamed, and 5 tests are new.
- vet, tests, race and lint pass. Coverage is health 95.8% and garminsync 97.2%.

No critical or important findings.

## Minor (deferred, for the owner)

1. **The model's tool order depends on Go's package start-up order.**
   - Today, activities starts before health only because both import `internal/server`.
   - Only `chats.TestDefinitions` pins the order, and it runs in the chats test binary.
   - Options: a test of `llmtools.Build` order in `cmd/vibe-training`, or make the order explicit.
2. **No test covers a rejected Garmin key during the health phase.** The code path is shared with the activities phase. The gap existed before the move.
3. `TestCorruptHealthRowsAreReported` now only tests `refused_health_types` rows. It could be renamed `TestCorruptRefusedHealthTypesAreReported`.
4. The comment on `dataTools` in `internal/health/tools.go:16` says "stored Garmin data". In this package it reads only health days.

## Declined to judge

- Whether the tool order has to stay fixed, for prompt caching or model behaviour.
