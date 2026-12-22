# Go lint rules — decisions (agreed 2026-12-13)

Config: `.golangci.yml`. Rules written up in `docs/guidelines/go.md`.

1. **golangci-lint v2** is the Go linter and formatter, pinned in `go.mod`
   with the `tool` directive. `make lint` runs `golangci-lint fmt --diff`
   and `golangci-lint run` instead of `gofmt`, `go vet` and `staticcheck`,
   all of which now run inside golangci-lint. The separate staticcheck
   tool was removed. `go fix -diff` and govulncheck stay as they were.
2. **Config: docker/compose's `.golangci.yml`**, with its Docker-only parts
   removed: the containerd `errdefs` ban, the "library must not import the
   CLI" rule, the `distribution` and `gotest.tools` module bans,
   testifylint, and the `e2e` build tag. The testify ban now says "use the
   standard testing package", and the yaml.v2 ban says "use yaml.v3".
3. **errcheck exclusions** (not in compose's config): `(*sql.Rows).Close`,
   `(*sql.DB).Close`, `(io.ReadCloser).Close` and `io.WriteString`, with
   the reason written in the config.
4. **Existing code fixed in the same change**, so lint passes from the
   start: `t.Context()` in tests, `http.NoBody`, the `sync` name shadowing,
   `return x, rows.Scan(&x)` split in two (the order of the read and the
   call isn't defined in Go), 2 long lines, `errors.New`, and unused test
   parameters.
5. **go.md:** the rules are merged into the existing Style, Errors,
   Dependencies and Commands sections.
6. **Branch:** `go-lint-rules`, from main.
7. **Tests:** `make test-go` runs only the Go tests and `make test-web` only
   the web tests. `make test` runs both and also builds the web app. Go tests
   go through gotestsum (pinned as a `go tool`) with `--format testname`, which
   prints one line per test as it finishes, and always use `-count=1` (no
   test cache). The coverage check reads gotestsum's package lines.
8. **Prompt tests** check only the parts the code fills in (date, activity
   types, data line, memory block) and the order of the rule blocks, so the
   prompt wording can change without touching the tests. The `data: ` label
   is treated as fixed.
9. **Task runner: keep Make.** We looked at Task, just, Mage and npm
   scripts. Make already works, CI calls it, and the docs name it.
