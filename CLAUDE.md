# vibe-training

A self-hosted training app that suggests runs based on Garmin data (sleep, HRV, running and strength load). Open source (AGPL-3.0); each person runs their own single-user copy. Approved design: `docs/designs/2026-12-04-training-app-design.md`.

## How we work

We go through these phases in order. Don't move to the next one until I agree the current one is done.

1. **Planning.** Define what the app is for, who uses it, the main features, and the rough stages.
2. **Design.** Decide the architecture, data model, screens and how things fit together.
3. **Coding.** Build one stage at a time, following the agreed plan.

### Rules for every conversation

- **Ask when something is missing.** If my request or plan has gaps, unclear parts or contradictions, ask me before you assume anything. Ask one question at a time, and give options when that helps. When there is a stream of questions, put them in a doc (each with options, trade-offs and your pick) for me to answer there; I ask clarifying questions in chat.
- **Point out risks and missing pieces** in my ideas, such as edge cases, scope that is too big, or features that depend on each other.
- **I decide technical design, data structures and flows.** Never assume, and never treat them as agreed without asking me. Propose options with trade-offs and your pick, then wait for my explicit answer. If I don't answer a point or move on to something else, it is still open: never mark it agreed or write it down as decided. Nothing is "left to the builder." Mark your sketches as not decided.
- **Keep it simple.** Build only what the current stage needs. No features or setup "for later."
- **Record decisions.** When we agree on something important, write it down in `docs/` so it survives between sessions.
- **Never run the app on port 8080 (or other conventional ports) locally.** The app uses 47813, the Vite dev server 47814.

### Remind me to brainstorm

Use the `superpowers:brainstorming` skill for planning and design work. If I start planning, describing features or asking for a design without having asked to brainstorm, remind me first:

> Tip: say "brainstorm" (or "use the brainstorming skill") so we go through it step by step.

Then go ahead with the brainstorming skill unless I say no.

After a design is approved, use `superpowers:writing-plans` to turn it into steps. Build them with `superpowers:subagent-driven-development` and `superpowers:test-driven-development`.

### Code quality

- Follow `docs/guidelines/go.md` for the server and `docs/guidelines/react.md` for the client.
- Every task goes through the review loop in `docs/guidelines/review.md`: a fresh `feature-dev:code-reviewer` after every task, `/code-review high` on the whole stage at the end, fix and re-review until no findings come back, and bring it to me after 3 rounds.

## Where things are kept

- `docs/designs/` holds the approved design documents.
- `docs/plans/` holds the step-by-step plans for building.
- `docs/guidelines/` holds the coding guidelines and the review process.
- `CLAUDE.md` is this file. Keep it short, and update it when the technology, project layout or commands are decided.

## Technology

- Backend: Go, standard web server, one program that also serves the built React files.
- Frontend: React with Vite.
- Garmin: `github.com/dianabarsan/garmin-training/garmin-connect` (tagged releases); `garmin-mcp` for LLM tool calls.
- LLM: OpenAI-compatible chat API with tool calling (OpenRouter first).
- Database: a SQLite file, standard SQL only, migrations with a tool that also supports Postgres.
- Hosting: local only for now; options in `docs/designs/2026-12-08-hosting-options.md`.
- Docs: the README must let someone else set up their own copy. Update it in every stage.

## Project layout

- `cmd/vibe-training/`: startup (config, server, shutdown) and the `hash-password` command.
- `internal/auth/`, `internal/config/`, `internal/server/`: Go packages, one per area.
- `internal/llm/`: OpenAI-compatible chat client.
- `internal/chat/`: chat turns, data tools, live stream hub.
- `internal/memory/`: memory entry checks and the about-me split.
- `internal/search/`: background embedding of past talk, vector encoding and cosine score.
- `internal/store/`: SQLite database, migrations and queries.
- `internal/garminsync/`: backfill and ongoing sync of Garmin data into the store.
- `web/`: the React app; `web/embed.go` embeds the built files with `go:embed`.

## Commands

- `make test`: Go and web tests (also builds the web app).
- `make lint`: Go and web linters, formatting and type checks.
- `make run`: build the web app and run the server on http://localhost:47813 (reads `.env`).
- `make build`: build the `vibe-training` binary.
- `cd web && npm run dev`: Vite dev server with live reload on http://localhost:47814 (needs `make run` too).
- `docker build -t vibe-training .`: build the production image.
