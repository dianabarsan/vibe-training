# FIT parser handoff

**Superseded 2026-12-22:** no changes in garmin-training; vibe-training uses `DownloadActivity` and parses the FIT file itself (`docs/designs/2026-12-19-stored-fit-files-findings.md`).

**2026-12-19:** the owner chose to use `github.com/muktihari/fit` instead of writing a decoder (`docs/designs/2026-12-19-muktihari-fit-evaluation.md`). No separate repo: the work goes into garmin-training's library, `garmin-connect` (owner, 2026-12-19). The rules under `repo/docs/guidelines/` may still be useful there; the brief assumes we write the decoder.

Starter files for the FIT parser repo. Copy everything under `repo/` into the new repo's root:

```
cp -r docs/handoff/fit-parser/repo/. <new-repo>/
```

- `CLAUDE.md`: how we work (copied from vibe-training, trimmed to a library).
- `docs/brief.md`: what vibe-training needs and what we know about the files. Nothing in it is decided.
- `docs/guidelines/go.md`, `review.md`: the Go rules and the review loop.
- `docs/guidelines/structure.md`: rules for keeping the code untangled, and for file and variable names, from the sync rebuild.
- `.golangci.yml`, `Makefile`: lint and test setup. Set gci's local prefix once the module path is chosen.
- `docs/decision-log.md`, `docs/future-issues.md`: empty logs to start.

The sample FIT file is not included (it holds GPS positions). It is in the session scratchpad and can be downloaded again with `DownloadActivity`.
