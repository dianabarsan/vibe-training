# FIT parser (name not decided)

A Go library that reads FIT activity files. First user: vibe-training, which needs each run's per-second data again after Garmin removed its activity details endpoint. Starting brief: `docs/brief.md` (nothing in it is decided).

## How we work

We go through these phases in order. Don't move to the next one until I agree the current one is done.

1. **Planning.** Define what the library is for, who uses it, the main features, and the rough stages.
2. **Design.** Decide the API, the data types, and how the parts fit together.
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

### Remind me to brainstorm

Use the `superpowers:brainstorming` skill for planning and design work. If I start planning, describing features or asking for a design without having asked to brainstorm, remind me first:

> Tip: say "brainstorm" (or "use the brainstorming skill") so we go through it step by step.

Then go ahead with the brainstorming skill unless I say no.

In a brainstorm I lead: I choose the topics, their order and the ideas. Follow my thread, ask open questions about what I raise, point out risks, and record decisions. Don't propose content or move on to the next topic yourself.

After a design is approved, use `superpowers:writing-plans` to turn it into steps. In a plan, spell out every structure in full (types, signatures, formats), one field per line, and mark what changes from existing code. Build the steps inline yourself (`superpowers:executing-plans`) with `superpowers:test-driven-development`, and ask me about anything that needs a decision.

### Code quality

- Follow `docs/guidelines/go.md` (style, errors, security, testing) and `docs/guidelines/structure.md` (keeping parts untangled, file and variable names).
- Every task goes through the review loop in `docs/guidelines/review.md`: a fresh `feature-dev:code-reviewer` after every task, `/code-review high` on the whole stage at the end, fix and re-review until no findings come back, and bring it to me after 3 rounds.

## Where things are kept

- `docs/brief.md`: the starting brief from vibe-training.
- `docs/designs/`: the approved design documents.
- `docs/plans/`: the step-by-step plans for building.
- `docs/guidelines/`: the coding guidelines and the review process.
- `docs/decision-log.md`: every call Claude made on its own, with why and the cost if wrong.
- `docs/future-issues.md`: known problems we chose not to fix yet, each with when to look again.
- `CLAUDE.md` is this file. Keep it short, and update it when the technology, layout or commands are decided.

## Technology

- Go, standard library first. Module path, Go version and license: not decided.
- Go dev tools, pinned in `go.mod` with the `tool` directive: golangci-lint (`.golangci.yml`, copied from vibe-training, based on docker/compose's), gotestsum, govulncheck.
- Docs: the README must let someone else use the library. Update it in every stage.

## Layout

Not decided.

## Commands

- `make lint`: formatting, `go fix`, golangci-lint and govulncheck; all must report nothing.
- `make test`: the tests with `-race -cover`, one line per test; fails below 95% coverage per package.
- `make fuzz`: the fuzz tests for a short, fixed time.
