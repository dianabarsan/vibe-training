# Structure guidelines: keeping code untangled

Rules learned in vibe-training while rebuilding its Garmin sync (`internal/garminsync`, about 1,950 lines, became `internal/syncer`, about 1,400 lines, with the same tests and coverage). Each rule names the tangle it prevents. Reviewers check every change against these, as with `go.md`.

The goal (owner, 2026-12-18): a clear line between what each part does, and no job spread across many functions.

## Parts and their lines

1. **One owner per job.** Each job (reading the file header, decoding a record, turning raw values into units) lives in one place. If the end of one job is spread over several functions on several types, merge it. (garminsync split "end a sync" across seven functions on two types.)
2. **No thin layers.** A type that only holds another type and forwards its calls is removed. One type per real role. (garminsync's `Feature` only wrapped its `Worker`.)
3. **Pass what a part needs, not the whole parent.** A part gets the values it uses as fields or arguments, not a pointer back to its caller so it can call the caller's methods. (garminsync's `syncRun` kept a `worker` pointer to call four of its methods.)
4. **Decide in pure functions, act around them.** The logic that decides what to do is a plain function of its inputs: no I/O, no clock, no hidden state. The code that reads input and writes output calls it. (syncer's `planJobs` decides every fetch from a few values and is tested with plain tables.)
5. **Small public surface.** Export only what a user of the package calls. Everything else stays unexported. (garminsync exported names nobody outside used.)
6. **No shared abstraction before the second user.** Each case stays separate and plain until a second one needs the same thing; then the abstraction is added with that second case. (syncer has no shared "data type" interface; it comes with the next type.)

## State

7. **One place for each fact.** A fact is stored once. No copy in memory of what the input or the database already holds, and no field that mirrors another. (garminsync kept the "refused types" fact in five places.)
8. **No counters kept only for a report.** If a value exists only to be printed or logged, compute it when it's needed, or drop it. (garminsync kept maps of saved ids only to fill one log row.)
9. **One request, one value.** A request or a result is one struct passed whole, not several loose fields set in different places. (garminsync held a sync request in four pieces.)

## Data shapes

10. **Typed values, not encoded strings.** Never pack data into a string and parse it back (`"splits:" + id`, then `TrimPrefix`). Use a struct, separate fields, or separate columns. (garminsync's failure keys were parsed back in Go and in SQL.)
11. **Match by key, not by position.** Two lists that must stay in the same order to work together are a bug waiting to happen. Look things up by name or id. (garminsync matched health items to types by index.)
12. **One way to do each thing.** One function records an error, one path retries. Two or three ways to do the same job is a finding. (garminsync had three ways to write a sync error and three retry paths.)

## Files and names

13. **A file has one job and is named after it.** `header.go` reads the header; `record.go` decodes records. Don't split a job across files, and don't make a file for a single tiny function that belongs with its caller. (garminsync had a 36-line file with one function, and methods of one type spread over several files.)
14. **File order follows reading order:** a function, then the helpers it calls, next to each other.
15. **Test files match the file they test** (`header_test.go` for `header.go`, `header_internal_test.go` for unexported tests). Test helpers and fakes go in `helpers_test.go` (one per package); shared code helpers go in `utils.go`. Packages are never named `util`, `common` or `helpers`. (Owner, 2026-12-16.)
16. **Names don't clash with the standard library.** A package or type named like a standard package (`sync`, `bytes`, `binary`) is renamed. (vibe-training named its package `syncer`, not `sync`.)
17. **Descriptive names, everywhere.** Every variable, parameter, receiver and loop variable says what it holds (`record`, `definition`, `offset`, `index`): no single letters or two-letter codes (`mu`, `tt`), even in small scopes. Allowed short forms: `i` (loop index), `id`, `ok`, `at`, `to`, `by`, `ms`, `tz`, and `t *testing.T`. (Owner, 2026-12-17.)
18. **No stutter:** `fit.FitFile` becomes `fit.File`.
19. **One word for one idea.** Pick a term and use it everywhere: in code, docs, tests and errors. (vibe-training renamed every "kind" to "type", owner 2026-12-17.) Use the FIT profile's own names for its messages and fields (`record`, `lap`, `session`, `heart_rate`) unless the owner decides otherwise.
20. **Identifier columns and keys are named `<table_name>_id`** if the library ever stores anything (owner rule from vibe-training).

## Comments

21. **Comments say why, and stay true.** A comment that names a function, constant or behaviour is updated in the same change that renames or removes it. Stale comments are findings. (garminsync's comments named constants in the wrong package.)

## Process that keeps it untangled

22. **Findings first, then design.** Before rebuilding a part, write its tangles down as numbered findings (what, where, why it hurts), with nothing decided. The owner reads them, then the design is agreed.
23. **Rebuild beside, then compare.** A large rework is built as a new package next to the old one, then compared (a side-by-side doc with diagrams and line counts) before the old one is deleted.
24. **Every call Claude makes is logged** in `docs/decision-log.md` (what, why, cost if wrong), including renamed or merged tests and deviations from the plan.
