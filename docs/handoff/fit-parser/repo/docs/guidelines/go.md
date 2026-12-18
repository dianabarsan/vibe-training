# Go guidelines

These rules apply to every Go file in this repo. Reviewers check every change against them.

## Layout

- A library: no `main`, no server. The public package sits at the module root; code users shouldn't import goes under `internal/`.
- The public API stays as small as the agreed design. Nothing exported "for later".
- One file per responsibility, named after it. Functions that work together sit next to each other.

## Style

- **Linting and formatting:** golangci-lint (`.golangci.yml`, based on docker/compose's) is the linter and the formatter (gofumpt and gci). It must report nothing. A `//nolint` names the linter and says why.
- **Imports:** three groups in this order: standard library, third-party, this module (gci).
- **Line length:** at most 200 characters (lll).
- **Complexity:** cognitive complexity at most 30 per function (gocognit). gocyclo is off on purpose: it charges a flat guard clause like a nested branch.
- **Names:** descriptive names for variables, functions and types; say what a thing is or does (`appData`, `osDependentRunDir`), not a short code for it.
- **Grouping:** functions that work together sit next to each other in the file, in the order they are read: a function, then the helpers it calls.
- **Blank lines inside a function:** separate the logical steps with one blank line, so each block does one thing. Example (from docker/compose):

  ```go
  func osDependentRunDir() (string, error) {
      flags := []uint32{windows.KF_FLAG_DEFAULT, windows.KF_FLAG_DEFAULT_PATH}
      for _, flag := range flags {
          p, _ := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, flag|windows.KF_FLAG_DONT_VERIFY)
          if p != "" {
              return filepath.Join(p, "docker-compose"), nil
          }
      }

      appData, ok := os.LookupEnv("LOCALAPPDATA")
      if ok {
          return filepath.Join(appData, "docker-compose"), nil
      }

      home, err := os.UserHomeDir()
      if err != nil {
          return "", err
      }
      return filepath.Join(home, "AppData", "Local", "docker-compose"), nil
  }
  ```

  Each block tries one place: known folders, then the environment variable, then the home folder.
- **Strings:** `fmt.Fprintf(w, ...)` over `w.WriteString(fmt.Sprintf(...))`.
- **Modern Go:** use the language and standard library of the Go version in `go.mod` (`for i := range n`, `min`/`max`, `slices`/`maps`, iterators, `sync.WaitGroup.Go`). `go fix -diff ./...` (the built-in modernizers) must report nothing.
- **Logging:** `log/slog` only, with structured key/value fields (`slog.Info("sync done", "activities", n)`). Text handler. Never `fmt.Println` or the old `log` package for app logs.
- **Naming:** follow [Effective Go](https://go.dev/doc/effective_go) and [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments). Every variable, parameter, receiver and loop variable has a descriptive name (`worker`, `chunk`, `day`, `index`), never a single letter or a two-letter code (`mu`, `tt`), even in small scopes. Real words (`id`, `ok`, `at`, `to`, `by`) and these well-known short forms are fine: `i` (loop index), `tx` (transaction), `ms` (milliseconds), `tz` (time zone), `ip`. The one other exception is `t *testing.T` in tests, which Go tooling expects. (Owner, 2026-12-17.) No stutter (`auth.AuthSessions` → `auth.Sessions`).
- **Database functions start with the verb of what they do:** a read is `Get<what it gets>` (`GetRefusedHealthTypes`, `GetSyncs`, `GetCountsByType`), a write names its action (`Set…`, `Clear…`, `Upsert…`, `Record…`, `Replace…`). These are database reads, not the field getters Effective Go tells you to name without `Get`.
- **Small interfaces,** defined by the package that uses them, not the one that implements them. An interface only exists when there are two implementations (a real one and a test fake counts) or a package boundary needs it.
- **Doc comments:** every exported name has one, starting with the name. Comments explain *why*, not *what*. Delete comments that repeat the code.
- **Functions:** small, with a single purpose. Aim for 30 lines or fewer (40 for tests); a longer function needs a clear reason. Return early instead of nesting. If a function needs a comment to split it into sections, split it into functions. Name each helper after the one thing it does.
- **Wrapped calls and literals:** when a call, function signature or composite literal doesn't fit on one line, put each argument, parameter or field on its own line (with a trailing comma), so it's clear which value goes where. Never wrap partway through a list.
- **JSON in code:** a JSON literal in Go code (schemas, fixtures, expected values) is written one value per line with 2-space indents, the way `JSON.stringify(value, null, 2)` prints it, so it reads easily. An object with a single key may stay on one line (`{"error": "slow"}`), and so may JSON compared byte for byte or sent to the model as exact text.
- **Values:** no magic values. Name constants (`maxLoginFailures = 5`) or take them from config.

- **Text sent to the model is not wrapped for line length.** Prompts and tool texts reach the model exactly as written, so a line break added to please `lll` changes what the model reads. Keep such a constant as one block and mark it `//nolint:lll // model text, not code`. (Owner, 2026-12-16.)

## Errors

- Every error is handled or returned. Never `_ =` an error without a comment. Any exception is set in `.golangci.yml`, with a reason.
- Wrap errors with context: `fmt.Errorf("fetch sleep for %s: %w", day, err)`. Use `errors.Is` and `errors.AsType` (or `errors.As`) for checks, never string matching. Combine several errors with `errors.Join`.
- `panic` is only for programmer mistakes at startup, never for bad input or a failing network.
- Errors say where in the file the problem is (byte offset, message number) so a bad file can be debugged.

## Security

- **Input is untrusted.** Files come from the network. A malformed, truncated or hostile file returns an error; it never panics, never loops forever, and never allocates more than its own size justifies. Every length read from the file is checked against the bytes left before it is used.
- **Fuzzing:** the decoder has a `Fuzz` test (`testing.F`) seeded with the test files; it runs in CI for a short time and finds no crash.
- `govulncheck ./...` runs in `make lint` and must report no reachable vulnerabilities.

## Concurrency and time

- The library keeps no global mutable state; two files can be decoded at the same time. Tests run with `-race`.
- Nothing reads the current time. Times come from the file.
- Calls that read from an `io.Reader` that may block take a `context.Context` only if the design says so.

## Dependencies

- Standard library first. A new dependency needs a reason in the commit message: what it saves us, and why the standard library isn't enough.
- **Banned packages** (depguard, gomodguard): `io/ioutil`, `github.com/pkg/errors`, `gopkg.in/yaml.v2`, `golang.org/x/exp/maps`, `golang.org/x/exp/slices` (use the standard library or yaml.v3), and testify (use the standard `testing` package).
- **Tools** (`golangci-lint`, `govulncheck`, `gotestsum`) are pinned in `go.mod` with the `tool` directive (`go get -tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`) and run with `go tool golangci-lint`. Their versions live in `go.mod`/`go.sum` next to everything else, and no one installs them by hand.

## Testing

- **Write the test first** (red, green, refactor). Every behavior in the spec or plan has a test, and every bug fix starts with a test that reproduces it.
- **Table-driven tests** where cases differ only in input and expected output. Name each case after the behavior (`"expired token is rejected"`).
- **Test behavior through the package's public API.** Don't test private helpers directly unless they hold real logic that's hard to reach otherwise.
- **No network** in tests. Test files live in `testdata/`; they hold no personal data (no real GPS positions) unless the owner agreed to it.
- **Edge cases** are tested on purpose: empty input, a truncated file at every boundary (header, definition, data record, CRC), wrong sizes, unknown messages and fields, invalid values, big- and little-endian definitions.
- **Coverage:** `make test` runs the tests with `-race -cover` on every check. Every package keeps at least 95% coverage; `make test` fails below it.
- Tests are readable on their own: setup, action, check. Shared setup goes in small helpers marked with `t.Helper()`.
- **Utils for code, helpers for tests.** A file of shared code helpers is named `utils.go` (its tests in `utils_test.go`); `helpers_test.go` (and `helpers_internal_test.go`) holds only test helpers and fakes, never tests. This is about file names; packages are still never named `util`, `common` or `helpers`. (Owner, 2026-12-16.)
- **Files are named subject first, then type:** `activities_queries.go`, `activities_tools.go`, `health_queries.go`, never `queries_activities.go`, so a subject's files sort together. (Owner, 2026-12-17.)
- **Test files match the file they test:** tests for `sync.go` live in `sync_test.go` (or `sync_internal_test.go` when they need the package's unexported names). Exceptions: `export_test.go` (the Go convention for exposing internals to tests) and one `helpers_test.go` per package for shared fakes and helpers, which holds no tests. A package with both external and internal tests may also have a `helpers_internal_test.go`, because the two test packages can't share helpers.

## Commands

- `make lint`: `go tool golangci-lint fmt --diff ./...` and `go fix -diff ./...` (both must print nothing), `go tool golangci-lint run ./...`, `go tool govulncheck ./...`
- `make test`: `go tool gotestsum --format testname -- -count=1 -race -cover ./...`, one line per test; fails when a package is below 95% coverage
- `make fuzz`: the fuzz tests for a short, fixed time
