# vibe-training

A self-hosted training app that suggests runs based on Garmin data (sleep, HRV, running and strength load). Open source (AGPL-3.0); each person runs their own single-user copy. Approved design: `docs/designs/2026-12-04-training-app-design.md`.

## How we work

We go through these phases in order. Don't move to the next one until I agree the current one is done.

1. **Planning.** Define what the app is for, who uses it, the main features, and the rough stages.
2. **Design.** Decide the architecture, data model, screens and how things fit together.
3. **Coding.** Build one stage at a time, following the agreed plan.

### Rules for every conversation

- **Ask when something is missing.** If my request or plan has gaps, unclear parts or contradictions, ask me before you assume anything. Ask one question at a time. When there is a stream of questions, put them in a doc for me to answer there; I ask clarifying questions in chat.
- **Ask, don't suggest.** When you find a problem or something to decide, describe it and ask me what I want. Don't offer options or your pick. I ask for your suggestions when I want them, and then you give options with trade-offs and your pick.
- **Chat messages are at most 25 lines.** Anything longer (code walk-throughs, comparisons, lists of questions) goes in a doc in `docs/`, and the chat message points to it.
- **Chat in caveman style:** short sentences, small words, no filler. Code, docs and commit messages stay in normal language.
- **Point out risks and missing pieces** in my ideas, such as edge cases, scope that is too big, or features that depend on each other.
- **I decide technical design, data structures and flows.** Never assume, and never treat them as agreed without asking me. Wait for my explicit answer. If I don't answer a point or move on to something else, it is still open: never mark it agreed or write it down as decided. Nothing is "left to the builder." Mark your sketches as not decided.
- **Keep it simple.** Build only what the current stage needs. No features or setup "for later."
- **Record decisions.** When we agree on something important, write it down in `docs/` so it survives between sessions.
- **Log every decision you make.** Each time you decide something yourself (a name, where code goes, a test approach, a deviation from a plan), add a line to `docs/decision-log.md` right away: what you decided, why, and what it costs if wrong. These are your calls, not agreed decisions.
- **Never run the app on port 8080 (or other conventional ports) locally.** The app uses 47813, the Vite dev server 47814.

### Remind me to brainstorm

Use the `superpowers:brainstorming` skill for planning and design work. If I start planning, describing features or asking for a design without having asked to brainstorm, remind me first:

> Tip: say "brainstorm" (or "use the brainstorming skill") so we go through it step by step.

Then go ahead with the brainstorming skill unless I say no.

In a brainstorm I lead: I choose the topics, their order and the ideas (features, layouts, parts). Follow my thread, ask open questions about what I raise, point out risks, and record decisions. Don't propose content or move on to the next topic yourself.

After a design is approved, use `superpowers:writing-plans` to turn it into steps. Build them with `superpowers:subagent-driven-development` and `superpowers:test-driven-development`.

### Code quality

- Follow `docs/guidelines/go.md` for the server and `docs/guidelines/react.md` for the client.
- Every task goes through the review loop in `docs/guidelines/review.md`: a fresh `feature-dev:code-reviewer` after every task, `/code-review high` on the whole stage at the end, fix and re-review until no findings come back, and bring it to me after 3 rounds.

## Where things are kept

- `docs/designs/` holds the approved design documents.
- `docs/plans/` holds the step-by-step plans for building.
- `docs/guidelines/` holds the coding guidelines and the review process.
- `docs/decision-log.md` lists every call Claude made on its own, with why and the cost if wrong.
- `docs/future-issues.md` tracks known problems we chose not to fix yet, each with when to look again.
- `CLAUDE.md` is this file. Keep it short, and update it when the technology, project layout or commands are decided.

## Technology

- Backend: Go, standard web server, one program that also serves the built React files.
- Frontend: React with Vite.
- Go dev tools, pinned in `go.mod` with the `tool` directive: golangci-lint (`.golangci.yml`, based on docker/compose's), gotestsum (test output), air (`make dev` restarts), govulncheck.
- Garmin: `github.com/dianabarsan/garmin-training/garmin-connect` (tagged releases); `garmin-mcp` for LLM tool calls.
- LLM: OpenAI-compatible chat API with tool calling (OpenRouter first).
- Database: a SQLite file, standard SQL only, migrations with a tool that also supports Postgres.
- Hosting: local only for now; options in `docs/designs/2026-12-08-hosting-options.md`.
- Docs: the README must let someone else set up their own copy. Update it in every stage.

## Project layout

One package per feature (decisions in `docs/designs/2026-12-13-refactor-findings.md`). How to add a feature: `docs/guidelines/go.md`, Layout. Map of packages, tables, routes and tools: `docs/architecture-map.md`.

- `cmd/vibe-training/`: startup (config, server, shutdown); one run mode.
- `cmd/hash-password/`: reads a password from stdin and prints its bcrypt hash.
- `internal/auth/`: password, sessions, login rate limit, and the login, logout and `/api/check-auth` routes with the login check.
- `internal/config/`: settings from the environment.
- `internal/server/`: `server.New(cfg, files, features)`: open routes, the login check around every feature route, the web app; `utils.go` for feature handlers.
- `internal/llmconnector/`: OpenAI-compatible chat and embeddings client.
- `internal/llmtools/`: registry of the tools the model can call (each feature registers a builder in `init`, `main.go` builds them once at startup), argument and date-range checks.
- `internal/chats/`: the chat feature: turns, the `chats` and `messages` tables (and, for now, the memory writes of `remember` and `forget`), the `/api/chats` routes and live streams, `get_chat`, the tool runner.
- `internal/errorlog/`: the `errors` table; `Add` takes a `*sql.DB` or the caller's `*sql.Tx`.
- `internal/formatters/`: units (km, pace, h:mm:ss) and tool action lines.
- `internal/memories/`: the memory feature: the `about_me`, `memories` and `memory_archive` tables, the split worker, the `/api/memory` routes and the `remember`, `forget` and `get_about_me_history` tools.
- `internal/history/`: the history feature: the `documents` table (searchable pieces of past talk, `history.Add` in the caller's transaction), the waker, the background embedder, vector encoding and `GET /api/history/status`.
- `internal/search/`: the `search_past` tool: its query over the `documents` table and cosine score. No routes; `main.go` imports it so its tool registers.
- `internal/db/`: SQLite database, migrations and shared query helpers.
- `internal/garminconnector/`: Garmin Connect API client; counts the requests it sends.
- `internal/activities/`: activities and their splits: the `activities` and `splits` tables, fetching them from Garmin (called by the sync), the activity `/api/data` routes and the `list_activities` and `get_activity` tools.
- `internal/health/`: daily health data: the `health_days` table, the health types, fetching them from Garmin (called by the sync), `GET /api/data/health-count` and the `get_sleep`, `get_daily`, `get_hrv` and `get_vo2max` tools.
- `internal/syncer/`: the Garmin sync: the worker (syncs and fetch history), the `sync_log`, `sync_log_detail` and `fetch_history` tables and the sync `/api/data` routes. It registers no tools.
- `internal/garminsync/`: the old sync, no longer wired in; kept only for comparison with `internal/syncer` and deleted later. Its tests are not run.
- `web/`: the React app; `web/embed.go` embeds the built files with `go:embed`.

## Commands

- `make test`: Go and web tests (also builds the web app).
- `make test-go` / `make test-web`: only the Go tests (gotestsum, one line per test) or only the web tests.
- `make lint`: Go and web linters, formatting and type checks.
- `make run`: build the web app and run the server on http://localhost:47813 (reads `.env`).
- `make build`: build the `vibe-training` binary.
- `make dev`: live-reload development; Go server restarted by air (`.air.toml`) on 47813, Vite on http://localhost:47814.
- `docker build -t vibe-training .`: build the production image.
