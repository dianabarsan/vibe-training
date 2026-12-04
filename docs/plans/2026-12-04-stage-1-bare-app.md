# Stage 1: Bare App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the review loop in `docs/guidelines/review.md` after every task (a fresh `feature-dev:code-reviewer` each round, repeat until no findings, bring it to the user after 3 rounds; `/code-review high` on the whole stage at the end). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A single Go program that serves a React page behind a single-user login. It runs locally and deploys to Fly.io with machines that stop when idle, and its README lets someone else run their own copy.

**Architecture:** Go's standard `net/http` server (1.22+ routing patterns) serves a small JSON API under `/api/` and the Vite-built React files, which are packed into the program with `go:embed`. Login checks a password against a bcrypt hash from configuration and sets an HMAC-signed session cookie. Stage 1 keeps no server-side state, so no database is involved (SQLite arrives in stage 2).

**Tech Stack:** Go 1.27, `golang.org/x/crypto/bcrypt`, React 19.3 + React Compiler + TypeScript + Vite, Vitest + Testing Library, Docker multi-stage build, Fly.io.

**Spec:** `docs/designs/2026-12-04-training-app-design.md` (stage 1 of "Stages"; sections "Single user and login", "Constraints", "Who it's for").

## Global Constraints

- Go module path: `github.com/dianabarsan/vibe-training`. Go version: `go 1.27`.
- One user per copy. No sign-up, no user table.
- Everything specific to one person comes from environment variables (Fly secrets in production), never from code. `.env.example` lists every setting.
- Keys and secrets are never sent to the browser and never logged.
- Same build locally and on Fly. No local-only code paths, apart from the `COOKIE_SECURE` setting.
- License: AGPL-3.0 (`LICENSE` at the repo root).
- README must let someone else set up their own copy. Every task that adds a setting or a command updates it.
- Fly: machines stop when idle (`auto_stop_machines = "stop"`, `auto_start_machines = true`, `min_machines_running = 0`).
- Standard library first. The only new Go dependency allowed in this stage is `golang.org/x/crypto`.
- Code follows `docs/guidelines/go.md` (server) and `docs/guidelines/react.md` (client). Every task passes `make lint` and `make test` before review.
- Coverage: 80% or more for each `internal/` package and for `web/src/`.

## Review Focus

1. **Someone guessing the password** on the public Fly URL → after 5 failed logins from one client IP within 15 minutes, `/api/login` returns 429 until the window passes. The client IP comes from the `Fly-Client-IP` header only when running on Fly (`FLY_APP_NAME` set), otherwise from `RemoteAddr`, so the header can't be spoofed locally to dodge the limit. Test in Task 3.
2. **A tampered, expired, or old-secret cookie** (for example after rotating `SESSION_SECRET`) → treated as logged out (401), never a 500. Tests in Task 2 and Task 3.
3. **Missing or too-short settings** (`APP_PASSWORD_HASH` unset, `SESSION_SECRET` under 32 bytes) → the program refuses to start and names the variable. Test in Task 1.
4. **Refreshing a deep link** like `/settings` on the phone → serves `index.html`, but an unknown `/api/...` path returns a JSON 404, not the HTML page. Test in Task 4.
5. **Logging in locally over plain `http://localhost`** → works when `COOKIE_SECURE=false`. On Fly the cookie is `Secure`. Test in Task 3.

---

### Task 1: Go skeleton, configuration and health check

**Files:**
- Create: `go.mod`, `cmd/vibe-training/main.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/server/server.go`, `internal/server/server_test.go`, `.gitignore`, `.env.example`, `LICENSE`, `Makefile`

**Interfaces:**
- Produces:
  - `config.Config{Port string; PasswordHash string; SessionSecret []byte; CookieSecure bool; OnFly bool}`
  - `config.Load(getenv func(string) string) (config.Config, error)`
  - `server.New(cfg config.Config) http.Handler`. Later tasks add routes inside it.

- [ ] **Step 1: Write the failing tests** in `internal/config/config_test.go`

```go
func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

var valid = map[string]string{
    "APP_PASSWORD_HASH": "$2a$10$abcdefghijklmnopqrstuuJ0x1rWg1fH3yV2b3zqv8m0e3wq6h3e2", // any bcrypt-shaped string
    "SESSION_SECRET":    strings.Repeat("s", 32),
}

func TestLoadDefaults(t *testing.T) {
    c, err := config.Load(env(valid))
    // err == nil; c.Port == "8080"; c.CookieSecure == true; c.OnFly == false
}
func TestLoadMissingPasswordHash(t *testing.T) // delete APP_PASSWORD_HASH → err message contains "APP_PASSWORD_HASH"
func TestLoadShortSessionSecret(t *testing.T)  // SESSION_SECRET of 31 bytes → err contains "SESSION_SECRET" and "32"
func TestLoadCookieSecureFalse(t *testing.T)   // COOKIE_SECURE=false → c.CookieSecure == false; COOKIE_SECURE=nonsense → error naming COOKIE_SECURE
func TestLoadOnFly(t *testing.T)               // FLY_APP_NAME=x → c.OnFly == true; PORT=9000 → c.Port == "9000"
```

And in `internal/server/server_test.go`:

```go
func TestHealthz(t *testing.T) // GET /healthz → 200, body "ok". No login needed (Fly health check).
```

- [ ] **Step 2: Run the tests to make sure they fail**

Run: `go test ./...`
Expected: FAIL (packages don't compile yet).

- [ ] **Step 3: Implement `config.Load` and `server.New`**

`Load` reads `PORT` (default `8080`), `APP_PASSWORD_HASH` (required), `SESSION_SECRET` (required, at least 32 bytes), `COOKIE_SECURE` (default `true`, parsed with `strconv.ParseBool`), and `FLY_APP_NAME` (non-empty means `OnFly`). It collects every problem into one error, so a new user sees all missing settings at once. `server.New` returns an `http.ServeMux` with `GET /healthz`.

`cmd/vibe-training/main.go`: `config.Load(os.Getenv)`. On error it prints the error and exits 1. Otherwise it listens on `":"+cfg.Port` with an `http.Server` that sets `ReadHeaderTimeout` 5s, `ReadTimeout` 15s, `WriteTimeout` 30s and `IdleTimeout` 120s, logs the port with `slog` (JSON handler when `FLY_APP_NAME` is set, text otherwise; never the settings), and shuts down cleanly on SIGINT/SIGTERM (Fly sends SIGINT when stopping an idle machine) via `signal.NotifyContext` and `http.Server.Shutdown` with a 10-second timeout. Routes use `ServeMux` method patterns (`"GET /healthz"`).

Also create:
- `.gitignore`: `.env`, `web/node_modules/`, `web/dist/*`, `!web/dist/.gitkeep`, `/vibe-training`
- `.env.example`: every variable with a one-line comment. `COOKIE_SECURE=false` with the comment "only for http://localhost".
- `LICENSE`: the AGPL-3.0 text. Copy `~/projects/garmin-training/LICENSE`, which is already AGPL-3.0.
- `Makefile` with targets `lint`, `test`, `web`, `run`, `build`. For now:
  - `lint`: `gofmt -l .` and `go fix -diff ./...` must print nothing, then `go vet ./...`, `go tool staticcheck ./...` and `go tool govulncheck ./...`. Pin both tools first: `go get -tool honnef.co/go/tools/cmd/staticcheck@v0.8.2` and `go get -tool golang.org/x/vuln/cmd/govulncheck@latest` (record the resolved version).
  - `test`: `go test -race -cover ./...`
  - Task 4 adds the frontend parts and fills in the rest.

- [ ] **Step 4: Run the tests to make sure they pass**

Run: `go vet ./... && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add go.mod cmd internal .gitignore .env.example LICENSE Makefile
git commit -m "feat: Go skeleton with configuration and health check"
```

---

### Task 2: Password check, session tokens and login limiter

**Files:**
- Create: `internal/auth/password.go`, `internal/auth/session.go`, `internal/auth/limiter.go`, `internal/auth/auth_test.go`

**Interfaces:**
- Produces:
  - `auth.HashPassword(plain string) (string, error)`. bcrypt, default cost.
  - `auth.CheckPassword(hash, plain string) bool`
  - `auth.NewSessions(secret []byte, ttl time.Duration, now func() time.Time) *auth.Sessions`
  - `(*Sessions).Issue() (token string, expires time.Time)`
  - `(*Sessions).Valid(token string) bool`
  - `auth.NewLimiter(max int, window time.Duration, now func() time.Time) *auth.Limiter`
  - `(*Limiter).Allowed(key string) bool`, `(*Limiter).Fail(key string)`, `(*Limiter).Reset(key string)`

- [ ] **Step 1: Write the failing tests** in `internal/auth/auth_test.go`

```go
func TestPasswordRoundTrip(t *testing.T)   // h, _ := HashPassword("correct horse"); CheckPassword(h, "correct horse") == true; CheckPassword(h, "wrong") == false; CheckPassword("not-a-hash", "x") == false
func TestSessionValid(t *testing.T)        // s := NewSessions(secret32, 30*24*time.Hour, clock); tok, exp := s.Issue(); s.Valid(tok) == true; exp == clock()+30 days
func TestSessionExpired(t *testing.T)      // advance clock 30 days + 1s → s.Valid(tok) == false
func TestSessionTampered(t *testing.T)     // flip one character in tok → false; "" → false; "garbage" → false; "a.b.c" → false (no panic)
func TestSessionOtherSecret(t *testing.T)  // token from secret A is invalid for Sessions built with secret B
func TestLimiter(t *testing.T)             // NewLimiter(5, 15*time.Minute, clock): 5× Fail("ip1") → Allowed("ip1") == false, Allowed("ip2") == true; advance 15 min → Allowed("ip1") == true; Reset("ip1") clears it immediately
```

- [ ] **Step 2: Run the tests to make sure they fail**

Run: `go test ./internal/auth/`
Expected: FAIL (undefined functions).

- [ ] **Step 3: Implement**

- **Token format:** `base64url(payload) + "." + base64url(HMAC-SHA256(secret, payload))`, with payload `"v1." + strconv.FormatInt(expiresUnix, 10)`. `Valid` compares MACs with `hmac.Equal`, then checks the expiry against `now()`. Any parse error means false.
- **Limiter:** a mutex-guarded `map[string][]time.Time` of failure times. Drop entries older than `window` on each call.

Add `golang.org/x/crypto` with `go get golang.org/x/crypto/bcrypt`.

- [ ] **Step 4: Run the tests to make sure they pass**

Run: `go test -race ./internal/auth/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/auth go.mod go.sum
git commit -m "feat: password check, signed session tokens, login limiter"
```

---

### Task 3: Login API, auth middleware and `hash-password` command

**Files:**
- Create: `internal/server/auth.go`, `internal/server/auth_test.go`
- Modify: `internal/server/server.go`, `cmd/vibe-training/main.go`, `README.md` (create), `.env.example`

**Interfaces:**
- Consumes: `config.Config`, everything from Task 2.
- Produces (HTTP):
  - `POST /api/login` with body `{"password": "..."}`:
    - correct → 204 and sets cookie `session`
    - wrong → 401 `{"error":"wrong password"}`
    - limited → 429 `{"error":"too many attempts, try again later"}`
    - bad body → 400
  - `POST /api/logout` → 204, and clears the cookie (`MaxAge -1`).
  - `GET /api/me` → 200 `{"loggedIn":true}` with a valid session, else 401 `{"error":"not logged in"}`.
  - `server.requireLogin(next http.Handler) http.Handler`. Every later `/api/` route except login is wrapped in it.
- CLI: `vibe-training hash-password` reads one line from stdin, then prints the bcrypt hash to stdout.

- [ ] **Step 1: Write the failing tests** in `internal/server/auth_test.go`

Build the server with a test config: a known password's hash, a 32-byte secret, `CookieSecure` true unless the test says otherwise. Use `httptest`.

```go
func TestLoginSuccess(t *testing.T)           // POST /api/login {"password":"pw"} → 204; Set-Cookie "session" is HttpOnly, Secure, SameSite=Lax, Path=/, Max-Age 2592000 (30 days)
func TestLoginWrongPassword(t *testing.T)     // → 401, no Set-Cookie
func TestLoginBadBody(t *testing.T)           // body "not json" → 400
func TestLoginRateLimited(t *testing.T)       // 5 wrong attempts from RemoteAddr 1.2.3.4 → 6th (even with the right password) → 429; a request from 5.6.7.8 still gets 204 with the right password
func TestLoginIgnoresFlyHeaderOffFly(t *testing.T) // OnFly=false: 5 wrong attempts each with a different Fly-Client-IP header, same RemoteAddr → 6th is 429
func TestLoginUsesFlyHeaderOnFly(t *testing.T)     // OnFly=true: limit keyed on Fly-Client-IP, not RemoteAddr
func TestCookieNotSecureLocally(t *testing.T)      // CookieSecure=false → Set-Cookie has no Secure attribute
func TestMe(t *testing.T)                     // no cookie → 401; cookie from login → 200 {"loggedIn":true}; cookie "session=tampered" → 401 (not 500)
func TestLogout(t *testing.T)                 // → 204, Set-Cookie session with Max-Age<0
func TestCrossOriginPostRejected(t *testing.T) // POST /api/login with "Sec-Fetch-Site: cross-site" → 403; with "same-origin" → handled normally
```

- [ ] **Step 2: Run the tests to make sure they fail**

Run: `go test ./internal/server/`
Expected: FAIL.

- [ ] **Step 3: Implement**

- **Handlers** live in `internal/server/auth.go`. Use a 1 KB `http.MaxBytesReader` on the login body.
- **CSRF:** `server.New` wraps the whole mux in `http.NewCrossOriginProtection().Handler(...)`.
- **Limiting:** use `auth.NewLimiter(5, 15*time.Minute, time.Now)` and check `Allowed` before checking the password. `Fail` on a wrong password, `Reset` on success.
- **Session length:** `auth.NewSessions(cfg.SessionSecret, 30*24*time.Hour, time.Now)`.
- **Client IP:** taken from `Fly-Client-IP` when `cfg.OnFly`, else the host part of `RemoteAddr`.
- **`main.go`:** if `os.Args[1] == "hash-password"`, run the command before `config.Load`. It needs no settings.
- **README:** create it with a "Setup" section: what the app is (2 lines, linking to the design), the prerequisites (Go 1.27, Node 22), how to create `APP_PASSWORD_HASH` (`echo -n 'your password' | go run ./cmd/vibe-training hash-password`), how to generate `SESSION_SECRET` (`openssl rand -base64 48`), and copying `.env.example` to `.env`. Note that changing `SESSION_SECRET` logs out every device.

- [ ] **Step 4: Run the tests to make sure they pass**

Run: `go vet ./... && go test -race ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/server cmd README.md .env.example
git commit -m "feat: login API with rate limit, session cookie and hash-password command"
```

---

### Task 4: React app, embedded in the Go program

**Files:**
- Create: `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/eslint.config.js`, `web/.prettierrc`, `web/index.html`, `web/src/main.tsx`, `web/src/App.tsx`, `web/src/App.test.tsx`, `web/src/api/client.ts`, `web/src/api/client.test.ts`, `web/src/features/login/LoginForm.tsx`, `web/src/features/login/LoginForm.test.tsx`, `web/src/test-setup.ts`, `web/embed.go`, `web/dist/.gitkeep`, `internal/server/spa.go`, `internal/server/spa_test.go`
- Modify: `internal/server/server.go`, `Makefile`, `README.md`

**Interfaces:**
- Consumes: the HTTP API from Task 3.
- Produces:
  - `web.Dist fs.FS`, the built files. Package `web` in `web/embed.go`: `//go:embed all:dist` + `fs.Sub(..., "dist")`.
  - `server.spaHandler(files fs.FS) http.Handler`
  - `server.New(cfg config.Config, files fs.FS) http.Handler`. This adds the `files` parameter. Update `main.go` and the existing tests (tests pass an `fstest.MapFS`).
  - Frontend: `api/client.ts` exports `me(): Promise<boolean>`, `login(password: string): Promise<"ok" | "wrong" | "limited">` and `logout(): Promise<void>`, all using `fetch` with `credentials: "same-origin"`.

- [ ] **Step 1: Write the failing Go tests** in `internal/server/spa_test.go`, using an `fstest.MapFS` with `index.html` ("<div id=root>") and `assets/app.js`

```go
func TestServesIndex(t *testing.T)        // GET / → 200, body contains "id=root"
func TestServesAsset(t *testing.T)        // GET /assets/app.js → 200, Content-Type javascript, Cache-Control contains "immutable"
func TestDeepLinkFallback(t *testing.T)   // GET /settings → 200, index.html body, Cache-Control "no-cache"
func TestUnknownAPIIs404JSON(t *testing.T) // GET /api/nope (logged in) → 404, Content-Type application/json
```

- [ ] **Step 2: Write the failing frontend tests.** `App.test.tsx` and `LoginForm.test.tsx` mock the `api/client` module with `vi.mock`. `api/client.test.ts` tests the three functions against a mocked `fetch`: 200, 401, 429 and a network error.

```tsx
test("shows login when logged out, then home after correct password")
//   me() resolves false → a password field and a "Log in" button are visible.
//   Type "pw", click → login called with "pw" and resolves "ok" → the text "You're logged in" and a "Log out" button are visible.
test("shows an error on wrong password")    // login resolves "wrong" → text "Wrong password"
test("shows a wait message when limited")   // login resolves "limited" → text "Too many attempts"
test("log out returns to the login form")
```

- [ ] **Step 3: Run both test suites to make sure they fail**

Run: `go test ./internal/server/` and `cd web && npm test`
Expected: both FAIL.

- [ ] **Step 4: Implement**

- **Frontend scaffold:** `npm create vite@latest web -- --template react-ts`, keeping only the files listed. Add dev dependencies `vitest`, `jsdom`, `@testing-library/react`, `@testing-library/user-event`, `@testing-library/jest-dom`.
- **npm scripts:** `"build": "tsc -b && vite build && touch dist/.gitkeep"` (the `touch` keeps the tracked placeholder so `go:embed` always has a file), `"test": "vitest run"`, `"dev": "vite"`.
- **`vite.config.ts`:** React plugin with `babel-plugin-react-compiler`. `server.proxy` sends `/api` and `/healthz` to `http://localhost:8080`. Test environment `jsdom`. `web/.npmrc` has `save-exact=true`.
- **`App.tsx`:** reads the startup `me()` result with the `use` hook inside `<Suspense>` (a short "Loading…" fallback), with an error boundary around the app. Then it shows a login form or a home screen. `LoginForm` uses `<form action>` with `useActionState` (result: wrong password, locked out, network error) and a submit button that reads `useFormStatus` to show it's busy. Home is a placeholder ("You're logged in" plus a Log out button). The form has a labelled password input with `autocomplete="current-password"`, works with the Enter key, and is usable on a phone screen (a viewport meta tag in `index.html`). No styling library in this stage.
- **`spaHandler`:** existing file → serve it with `http.FileServerFS`. Paths under `/assets/` get `Cache-Control: public, max-age=31536000, immutable`. Any other path that isn't a file → `index.html` with `Cache-Control: no-cache`.
- **Routing in `server.New`:** `/api/` routes first; unmatched `/api/` → JSON 404 (behind `requireLogin`); `/` → `spaHandler`.
- **Makefile:**
  - `web: cd web && npm ci && npm run build`
  - `test: web` → `go test -race -cover ./...` + `cd web && npm test -- --coverage` (Vitest coverage threshold 80% in `vite.config.ts`)
  - `lint` → also `cd web && npm run lint && npm run format:check && npm run typecheck` (ESLint with `typescript-eslint` recommended-type-checked, `react-hooks` `recommended-latest`, `jsx-a11y`; Prettier; `tsc --noEmit`)
  - `run: web` → `set -a; . ./.env; set +a; go run ./cmd/vibe-training`
  - `build: web` → `CGO_ENABLED=0 go build -o vibe-training ./cmd/vibe-training`
- **README:** add a "Run locally" section. `make run` opens on http://localhost:8080. For frontend work with live reload, run `make run` in one terminal and `cd web && npm run dev` in another, then open http://localhost:5173.

- [ ] **Step 5: Run everything to make sure it passes**

Run: `make test`
Expected: Go and Vitest both PASS.

Then check by hand: `make run`, open http://localhost:8080, log in with the password from `.env`, refresh on `/settings` (still the app), log out.

- [ ] **Step 6: Commit**

```bash
git add web internal/server cmd Makefile README.md
git commit -m "feat: React login and home screen served from the Go program"
```

---

### Task 5: Docker image, Fly.io deployment and full README

**Files:**
- Create: `Dockerfile`, `.dockerignore`, `fly.toml`
- Modify: `README.md`, `CLAUDE.md` (the "Commands" section)

**Interfaces:**
- Consumes: `make`-free build commands from Task 4 (the Dockerfile runs them directly).

- [ ] **Step 1: Write the Dockerfile**

Three stages:
1. `node:22-alpine`: `npm ci && npm run build` in `web/`
2. `golang:1.27-alpine`: copy the source and `web/dist` from stage 1, then `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /vibe-training ./cmd/vibe-training`
3. `gcr.io/distroless/static-debian12:nonroot`: copy the binary, `EXPOSE 8080`, `ENTRYPOINT ["/vibe-training"]`

`.dockerignore`: `.git`, `.env`, `web/node_modules`, `web/dist`, `docs`.

- [ ] **Step 2: Verify the image locally**

Run: `docker build -t vibe-training . && docker run --rm -p 8080:8080 --env-file .env vibe-training`
Expected: http://localhost:8080 shows the login page, and logging in works. Starting with no env file prints the list of missing variables and exits 1.

- [ ] **Step 3: Write `fly.toml`**

```toml
app = "CHANGE-ME"            # README tells each person to pick their own name
primary_region = "CHANGE-ME"

[http_service]
  internal_port = 8080
  force_https = true
  auto_stop_machines = "stop"
  auto_start_machines = true
  min_machines_running = 0

  [[http_service.checks]]
    method = "GET"
    path = "/healthz"
    interval = "30s"
    timeout = "5s"
    grace_period = "5s"

[[vm]]
  size = "shared-cpu-1x"
  memory = "256mb"
```

- [ ] **Step 4: Finish the README**

It's written for "someone like me" who has never seen the project. Sections, in order:
1. **What this is:** short version of the design's "Why", with a link to the design.
2. **Status:** "Stage 1 of 8: login and empty home screen", with the stage list from the design.
3. **What you need:** Go 1.27, Node 22, Docker (optional), a Fly.io account and `flyctl`.
4. **Setup:** from Task 3.
5. **Run locally:** from Task 4.
6. **Deploy to Fly.io**, step by step:
   - `fly launch --no-deploy --copy-config`, choosing your own app name and region
   - `fly secrets set APP_PASSWORD_HASH='…' SESSION_SECRET='…'` (single quotes, because bcrypt hashes contain `$`)
   - `fly deploy`
   - open `https://<app>.fly.dev`

   Then explain the first-load delay after idle (the machine is starting) and how to check logs (`fly logs`).
7. **Configuration reference:** a table of every environment variable, with required/default and meaning.
8. **Running the tests:** `make test`.
9. **License:** AGPL-3.0, in one sentence on what it means for people running a changed copy online.

- [ ] **Step 5: Fill in the "Commands" section of `CLAUDE.md`**

List `make test`, `make run`, `make build`, `cd web && npm run dev`, `docker build -t vibe-training .`, `fly deploy`. Replace the "To be filled in" line.

- [ ] **Step 6: Verify the deploy (needs the user)**

Deploying creates a Fly app and costs money, so ask the user before running `fly launch`/`fly deploy`. Once they agree:
- `fly deploy` succeeds, and `https://<app>.fly.dev/healthz` returns `ok`.
- Logging in from a phone works.
- After a few idle minutes, `fly status` shows the machine `stopped`, and the next page load starts it again.

- [ ] **Step 7: Commit**

```bash
git add Dockerfile .dockerignore fly.toml README.md CLAUDE.md
git commit -m "feat: Docker image, Fly.io config and setup README"
```
