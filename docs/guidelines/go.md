# Go guidelines (server)

These rules apply to everything under `cmd/` and `internal/`. Reviewers check every change against them.

## Layout

- `cmd/vibe-training/` holds only startup: read config, wire things together, run. No logic worth testing lives there.
- **One package per feature** under `internal/`: `activities`, `health`, `garminsync`, `chats`, `memories`, `history`, `search`. A feature owns its tables' queries, its routes and its tools. Other features read or write those tables only through it; the known exceptions are in `docs/future-issues.md`.
- **Shared pieces** are packages of their own: `config`, `auth`, `server` (routes, login check, handler helpers), `db` (open, migrate, shared query helpers), `errorlog`, `llmconnector`, `garminconnector`, `llmtools` (the tool registry), `formatters`. Packages are named after what they provide, never `util`, `common` or `helpers`.
- Files that change together live together. A file has one clear job. Split it when it no longer fits on a screen or two.
- No package-level mutable state. Dependencies (config, clock, database, HTTP clients) are passed in through constructors. The one exception is the tool registry: each feature adds its tool builder in `init`, before `main` runs.

### Adding a feature

1. Create `internal/<feature>/` with:
   - `feature.go`: `Start(env llmtools.Env, model llmconnector.Model, garmin garminconnector.Garmin, …) *Feature`, starting any background work, and `Shutdown()`, stopping it. Read the time through `env.Now`, never `time.Now()`.
   - `routes.go`, if it has routes: `func (feature *Feature) Routes() map[string]http.HandlerFunc`, keyed by `"METHOD /path"`. The server puts every route behind the login check. Use the `server` helpers (`ReadBody`, `WriteJSON`, `WriteError`, `InternalError`). A feature with live streams also implements `server.StreamEnder`.
   - `tools.go`, if the model can call it: `func init() { llmtools.Register(buildTools) }`, and one `TestTool<Name>Definition` per tool.
   - Its queries, next to the feature, for the tables it owns.
2. In `cmd/vibe-training/main.go`, `startFeatures`: call `Start`, add the feature to the `features` list if it has routes, and call its `Shutdown` in `shutdown` before the database closes. A feature with tools but no routes (like `search`) needs a blank import (`_ ".../internal/<feature>"`) so its `init` runs.
3. Add its routes to `TestStartFeaturesServesEveryRoute` and its tools to `TestMainBuildsEveryTool` in `cmd/vibe-training/main_test.go`.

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
- **Routing:** the standard `net/http.ServeMux` with method and path patterns (`mux.HandleFunc("POST /api/login", …)`, `r.PathValue("id")`). No third-party router.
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

- Every error is handled or returned. Never `_ =` an error without a comment. The only exceptions, set in `.golangci.yml`: closing `*sql.Rows` (we check `rows.Err()`), a `*sql.DB` or a body we only read, and `io.WriteString` in test handlers.
- Wrap errors with context: `fmt.Errorf("fetch sleep for %s: %w", day, err)`. Use `errors.Is` and `errors.AsType` (or `errors.As`) for checks, never string matching. Combine several errors with `errors.Join`.
- `panic` is only for programmer mistakes at startup, never for bad input or a failing network.
- HTTP handlers turn errors into a status code and a JSON body `{"error": "..."}`. Internal details go to the log, not to the client.

## Security

- Secrets (keys, password hash, session secret) are never logged, never returned to the browser, and never sent to the LLM.
- Every request body is size-limited (`http.MaxBytesReader`) and validated before use.
- **Cross-site requests:** the whole handler is wrapped in `http.NewCrossOriginProtection()`, so another website can't make the browser send logged-in POSTs (CSRF). Cookies are `HttpOnly`, `SameSite=Lax`, and `Secure` outside localhost.
- **Server timeouts:** `http.Server` always sets `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` and `IdleTimeout`. A zero timeout lets a slow client hold a connection forever. Long-running responses (LLM streaming, later) get their own per-request deadline via `http.ResponseController`.
- **Shutdown:** `main` uses `signal.NotifyContext` for SIGINT/SIGTERM and `Server.Shutdown`, so stopping the app never cuts a request or a database write in half.
- `govulncheck ./...` runs in `make lint` and must report no reachable vulnerabilities.
- Constant-time comparison for anything secret (`hmac.Equal`, bcrypt).
- SQL (from stage 2) always uses parameters, never string concatenation.

## Concurrency and time

- Anything shared between requests is guarded (mutex or channel) and covered by a test run with `-race`.
- Code that depends on the current time takes a `now func() time.Time`, so tests control the clock. Code with goroutines, timers or tickers is tested inside `testing/synctest` (`synctest.Test`), which runs on a fake clock, so tests never `time.Sleep`.
- Outgoing calls take a `context.Context` and respect cancellation and timeouts. Tests use `t.Context()`, never `context.Background()` or `context.TODO()` (forbidigo).

## Dependencies

- Standard library first. A new dependency needs a reason in the commit message: what it saves us, and why the standard library isn't enough.
- **Banned packages** (depguard, gomodguard): `io/ioutil`, `github.com/pkg/errors`, `gopkg.in/yaml.v2`, `golang.org/x/exp/maps`, `golang.org/x/exp/slices` (use the standard library or yaml.v3), and testify (use the standard `testing` package).
- **Tools** (`golangci-lint`, `govulncheck`, `air`, `gotestsum`) are pinned in `go.mod` with the `tool` directive (`go get -tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`) and run with `go tool golangci-lint`. Their versions live in `go.mod`/`go.sum` next to everything else, and no one installs them by hand.

## Testing

- **Write the test first** (red, green, refactor). Every behavior in the spec or plan has a test, and every bug fix starts with a test that reproduces it.
- **Table-driven tests** where cases differ only in input and expected output. Name each case after the behavior (`"expired token is rejected"`).
- **Test behavior through the package's public API.** Don't test private helpers directly unless they hold real logic that's hard to reach otherwise.
- **HTTP handlers** are tested with `httptest` through `server.New(...)`, the same way a browser hits them, including status codes, headers and cookies.
- **No real network or Garmin calls** in normal tests. Use fakes or `httptest.Server`. Live tests (if any) sit behind a build tag (`-tags live`), as in `garmin-training`.
- **Edge cases** are tested on purpose: empty input, malformed input, the limit and one past it, expiry exactly at the boundary, tampered data.
- **Coverage:** `make test-go` runs the tests with `-race -cover` on every check. Packages under `internal/` stay at **95% or more** of statements (`make test` fails below that), and new code shouldn't lower a package's coverage. `cmd/vibe-training` is outside the target: it holds only startup code. Coverage is a smoke alarm, not the goal. A reviewer can still ask for a missing behavior test above 95%.
- **Tool text is checked in one place:** each tool the model sees has one test, `TestTool<Name>Definition` (the tool name in CamelCase, e.g. `TestToolSearchPastDefinition` for `search_past`), in the package that owns the tool, and no other test checks that tool's description or parameters. Each one compares the whole description and the whole parameter schema. Text shared between tools, such as `llmtools.DateRule`, has its own single test where it is defined. Changing a tool's text or adding a tool then means changing or adding one test. (Owner, 2026-12-16.)
- Tests are readable on their own: setup, action, check. Shared setup goes in small helpers marked with `t.Helper()`.
- **Utils for code, helpers for tests.** A file of shared code helpers is named `utils.go` (its tests in `utils_test.go`); `helpers_test.go` (and `helpers_internal_test.go`) holds only test helpers and fakes, never tests. This is about file names; packages are still never named `util`, `common` or `helpers`. (Owner, 2026-12-16.)
- **Files are named subject first, then type:** `activities_queries.go`, `activities_tools.go`, `health_queries.go`, never `queries_activities.go`, so a subject's files sort together. (Owner, 2026-12-17.)
- **Test files match the file they test:** tests for `sync.go` live in `sync_test.go` (or `sync_internal_test.go` when they need the package's unexported names). Exceptions: `export_test.go` (the Go convention for exposing internals to tests) and one `helpers_test.go` per package for shared fakes and helpers, which holds no tests. A package with both external and internal tests may also have a `helpers_internal_test.go`, because the two test packages can't share helpers.

## Commands

- `make lint`: `go tool golangci-lint fmt --diff ./...` and `go fix -diff ./...` (both must print nothing), `go tool golangci-lint run ./...`, `go tool govulncheck ./...`
- `make test-go` (also part of `make test`): `go tool gotestsum --format testname -- -count=1 -race -cover ./...`, one line per test as it finishes
