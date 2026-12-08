# Training app: design

Status: approved · 2026-12-04

Stage 3's design is `docs/designs/2026-12-08-stage-3-chat-context-design.md`. It changes the stage list below.

## Why

I train with a mix of running and strength training and track my health with a Garmin watch. No app I've found adapts training to my sleep, HRV and the training I'm already doing across both kinds of training. Running apps ignore strength work, and strength apps ignore running.

This app plans my **running** based on my recovery and total training load. It **watches** my strength training without planning it, because I follow my own strength programs.

## Who it's for

Me first, and anyone like me. The project is open source and **self-hosted**: each person runs their own copy (their own Fly app or computer) with their own Garmin and LLM keys. Each copy is single-user. Garmin's terms allow the Personal API only for your own data, not multi-user apps, so there's no shared hosted version. This is the same model as `garmin-training`.


## Goals

- **Suggest today's run:** type, duration, and target pace or heart rate per part. The suggestion is based on recovery (sleep, HRV), recent running and strength load, and my "about me" text (which includes my goal).
- **Discuss every suggestion** in a chat built into the suggestion screen. Changes the chat proposes replace the card once I accept them.
- **Show dashboards** for past training (running volume, strength sessions) and health status (sleep, HRV, resting heart rate, VO2 max, and the app's own load numbers).
- **Estimate strength load per muscle group** from Garmin strength sessions, and answer questions like "has it been long enough since I trained glutes?"
- **Provide a general chat** with an LLM that sees my data.
- **Be usable from my phone, anywhere.**
- **Be easy for someone like me to set up.** The README files explain everything step by step: what the app does, getting a Garmin Personal API key and an LLM key, running it locally, deploying to Fly, and configuring it.

## Non-goals (for now)

- Planning or prescribing strength training. My own programs do that. Running comes first. The app may give **hints** about strength around planned runs (for example "long run Thursday, so no heavy legs Wednesday"), and I adjust my strength sessions myself.
- Full multi-week training plans. The app looks about a week ahead (see "Suggest a run"), but doesn't draw up a whole plan to race day.
- Sending workouts to the watch. The Garmin Personal API is read-only.
- Multiple users, sign-up, or sharing.

## Anti-goals (it would be a failure if…)

- …the numbers on the dashboard and the numbers the LLM reasons with disagree.
- …the model changes about-me (including my goal) without me asking. In stage 3 the model can't change about-me at all. Changing it from chat is Todo.
- …opening the app on my phone feels slow or unreliable because the server was asleep.
- …my Garmin key or LLM key could leak to the browser or to the LLM.
- …someone following the README can't get their own copy running without asking me.
- …anything personal (keys, my data, my about-me text) ends up in the repo.

## Constraints

- **Backend:** Go. **Frontend:** React.
- **Hosting:** Fly.io in production, with machines that **stop when unused** and start on the next request. During development it runs locally. It's the same build everywhere, with no special local-only version.
- **Garmin data:** comes from my existing `garmin-connect` Go library (module `github.com/dianabarsan/garmin-training/garmin-connect`, in `~/projects/garmin-training`). What the Personal API gives:
  - **Strength sessions:** totals per exercise (category, specific movement, sets, reps, heaviest weight, total weight lifted, time under load). No individual sets.
  - **Health data:** HRV (nightly, baseline, status), sleep, resting heart rate, Body Battery, stress, VO2 max, heart-rate zones.
  - **Not available:** laps, and as far as the documented tools show, Garmin's own "training status" and "training readiness."
- **How this app gets the library:** as a normal Go dependency on a tagged release (`garmin-connect/vX.Y.Z`), so the Fly build doesn't need my local folders. Improvements needed by this app are made in `garmin-training` and released as a new tag.
- **MCP server:** my `garmin-mcp` server (same repo) runs on its own Fly app. Starting it costs a cold start, so the app only calls it when the LLM actually needs more data.
- **LLM:** any provider with an **OpenAI-compatible chat API with tool calling**. The first one used is **OpenRouter**. The same adapter also covers OpenAI, Ollama (local, free) and others, so other people can bring their own. Base URL, key and model are set in configuration.
- **License:** AGPL-3.0, for this repo and for `garmin-training`. Anyone who runs a changed copy online must share their code. (It doesn't forbid commercial use. That was weighed against PolyForm Noncommercial, and open source won.)
- **Configuration:** everything specific to one person (keys, password, LLM settings) comes from environment variables or Fly secrets, never from the code. An example file lists every setting.
- **Database:** must be movable to Postgres later.

## Approaches considered

### How Go and React fit together

| Option | Trade-off | Decision |
|---|---|---|
| **Grit** (Go Gin + GORM with Next.js or Vite React, code generation, admin panel) | Lots of scaffolding, but a young project with a small user base. Its admin and user-management parts are built for multi-user apps, and its Next.js option needs a Node server next to Go. | Not chosen |
| **Plain Go server, with a Vite React app built into the same Go program** | No framework to outgrow, one small program that starts in milliseconds, simplest deployment. A few pieces Grit would generate (routing, login) are written by hand. | **Chosen** |
| Separate frontend and backend deployments | Two things to deploy and wake up, with no gain for one user. | Not chosen |

### How the LLM gets data

| Option | Trade-off | Decision |
|---|---|---|
| App calculates a summary, LLM reasons on it | Numbers match the dashboard and can be tested, and fewer tokens are used. The LLM only sees what we compute. | Part of chosen |
| LLM fetches everything through tools | Flexible, but slower, more expensive, and less predictable. | Part of chosen |
| **Both: summary first, `garmin-mcp` tools for anything more** | Consistent core numbers, with room to dig deeper. Improvements to `garmin-mcp` also help my use of it in Claude. | **Chosen** |

### How the app reaches Garmin

| Option | Trade-off | Decision |
|---|---|---|
| Everything through `garmin-mcp`, including dashboards | Garmin key in one place, but the MCP server would start on every dashboard load. | Not chosen |
| **App uses the `garmin-connect` library directly for dashboards and calculations, and connects to `garmin-mcp` only for LLM tool calls** | Dashboards are fast and don't wake the MCP server. The Garmin key is stored in both apps. | **Chosen** |

### Where data lives

| Option | Trade-off | Decision |
|---|---|---|
| **SQLite file on a Fly storage volume, backed up to object storage** | No database server, sleeps with the app, nearly free. | **Chosen** |
| Hosted Postgres | Another always-on, paid service for one person's data. | Not chosen. Migration later is kept easy (see below). |

## Decided

### Shape of the system

```
 Phone / browser
      │  HTTPS, logged-in session
      ▼
 ┌─────────────── Go app (one program, Fly.io, stops when idle) ───────────────┐
 │  React UI (built files packed into the program)                             │
 │  API ── Garmin sync ──▶ garmin-connect library ──▶ Garmin Personal API      │
 │      ── calculations (volume, load, trends, muscle load)                    │
 │      ── suggestions + chat ──▶ LLM provider (configurable)                  │
 │                         └── tool calls ──▶ garmin-mcp (separate Fly app)    │
 │  SQLite on Fly volume (cache, suggestions, chats, about-me)                 │
 └─────────────────────────────────────────────────────────────────────────────┘
```

### Single user and login

- One user. Logging in uses a password (stored as a hash) set through configuration, and gives a long-lived session cookie, so on my phone I log in rarely.
- There's no sign-up or user table beyond what the login needs.

### Garmin data

- The app fetches from Garmin through the `garmin-connect` library and **caches the data in SQLite**. Dashboards and calculations read from the cache.
- **Refresh:** when the app wakes or when I open a screen, it fetches anything newer than the last sync. A "refresh" button forces a fetch.
- **First run (backfill):** a one-time fetch of the **last 12 months**: all activities (runs, strength sessions with their per-exercise totals, others) and daily health data (sleep, HRV, resting heart rate, VO2 max). It's stored in SQLite **permanently**, so year-over-year volume comparisons work.
- **More history later:** a setting or button fetches another year further back, if 12 months proves too little.
- **Run splits are backfilled:** per-km splits for every run (small, one row per km), needed for best efforts (see "Running performance").
- **Detail on demand:** per-second series aren't backfilled (too big). They're fetched when needed, from the library or through `garmin-mcp` tools.
- The backfill shows progress, and if interrupted it picks up where it stopped instead of starting over.

### Calculations (done by the app, used by the dashboard and the LLM alike)

- Running volume: distance and time per week.
- Training load: the app's own measure built from heart-rate-zone time or training effect, with recent (acute) and longer-term (chronic) load.
- Recovery trends: HRV against baseline, sleep score and duration, resting heart rate.
- **Running performance:**
  - **Best efforts** for 1 km, 5 km, 10 km and half marathon, found as the fastest stretch of consecutive km splits in any stored run. This gives personal records over the stored history (the Personal API doesn't provide Garmin's own records), plus bests over the last ~8 weeks.
  - **Current fitness estimate** from the recent bests (a standard race-equivalence model, such as Daniels' VDOT or Riegel), cross-checked with Garmin's VO2 max.
  - **Training paces** derived from it (easy, tempo, threshold, interval), plus predicted race times for 5 km, 10 km, half and full marathon.
  - Suggested runs use these paces, so targets fit current fitness, not an old record. When fitness changes, the paces follow.
- Strength load per muscle group: each Garmin exercise is mapped to the muscles it works, weighted by volume. This also gives "days since muscle X was trained."

### Goal

- Not a separate setting. My goal is text in about-me.
- The app predicts times for 5 km, 10 km, half and full marathon.

### About me

- Part of memory: a block of text I write (goal, injuries, limits, preferences). The model splits it into entries. It's used as context in every suggestion and chat.

### Training history summary

- After the backfill, the LLM reads the stored history (the app's calculated numbers per week and month, not raw data) and writes a **history summary**: training patterns, volume trends, breaks, typical paces, how strength fits around running.
- It's stored and sent as context with every suggestion and chat, next to "about me."
- I can **read and edit** it, because the LLM can get things wrong. It's regenerated on request (a button), and the app offers to refresh it when it's more than a month old.
- It describes patterns. Exact numbers always come from the app's calculations, so the summary and dashboard never disagree.

### Suggest a run (first feature)

- One button produces today's run plus a short look ahead. Today's run has: type (easy, tempo, intervals, long, rest), total duration, parts with target pace or heart-rate zone, and a short "why" and what it trains. 
- The suggestion screen has a chat about that suggestion. When the chat lands on a change, the AI **proposes** a new version, shown under the current card with an **Accept** button. Only an accepted version replaces the card. The AI can't change the card on its own.
- **Look ahead.** With today's run, the app sketches the next ~7 days of running in one line each (for example "Thu no run · Fri 5 km easy · Sat long run 18 km"). Where it helps, it adds strength hints for those days ("no heavy legs Fri, long run Sat"). It's a sketch, not a commitment.
- **Continuity.** The look-ahead is saved. The next request sees the last look-ahead and what I actually did since, keeps the plan unless there's a reason to change, and says what changed and why.
- The app only plans runs. It doesn't know my future strength sessions. If I can't run on a planned day, I say so in the chat.
- Each suggestion is saved with its versions and reasons, so it can later be compared with the run I actually did.

```
┌───────────────────────────────────────────┐
│ Today: Easy run · 45 min                  │
│ Pace 6:10–6:30 /km · HR zone 2            │
│ Why: HRV below baseline, legs day         │
│      yesterday (squats, lunges)           │
├───────────────────────────────────────────┤
│ You: Can I do 35 min instead?             │
│ AI:  Sure. Proposed below ↓  [Accept]     │
│ [ type a message…                     ]   │
├───────────────────────────────────────────┤
│ Coming up (sketch, may change):           │
│ Thu  no run · no heavy legs (long run Sat)│
│ Fri  5 km easy                            │
│ Sat  long run · 18 km                     │
│ Sun  rest                                 │
└───────────────────────────────────────────┘
```

### LLM context

- Every suggestion and chat starts with: the calculated summary, the about-me text (with my goal), the history summary, and the current suggestion and look-ahead (if any).
- The LLM gets memory and tools over our own database. `garmin-mcp` comes only later, for per-second detail. When it does, the app connects to it, lists its tools for the LLM, runs any tool the LLM calls, and passes back the result.
- Keys stay on the server. The browser never sees the Garmin, LLM or MCP keys.

### Database and future Postgres

- Standard SQL only. Database code lives in one layer.
- Schema changes go through a migration tool that supports both SQLite and Postgres (for example `goose`).
- Moving later means replaying migrations on Postgres and copying the data across with a script or `pgloader`.

### Stages (built in this order)

1. **Bare app.** Go server and React page in one program, running locally, with login. Deployable to Fly. Done.
2. **Garmin data in.** 12-month backfill and ongoing sync through `garmin-connect`, stored in SQLite. Done.
3. **Chat with context.** See the stage 3 design.
4. **Model evals.** Compare models on my data and set the default model.
5. **Dashboards and calculations.** Training history and health status, with the calculations above.
6. **Strength load, basic.** Exercise-to-muscle mapping, load per muscle, "days since X." We come back to it later.
7. **Suggest a run.** Adds suggestions and corrections to past search.
8. **Context improvements.** Summaries, other context options if needed, and `garmin-mcp` detail.
9. **Strength load, full.**
10. **Suggest a workout.** Information only: points out muscle groups not trained in a while. It doesn't prescribe a strength session (see Non-goals), so it reuses the strength load numbers and doesn't need a second suggestion type.

The order of stages 5 to 10 is decided.

## Later ideas (not in the first version)

- **Fixed strength days in settings,** for example "heavy legs on Mondays." The look-ahead would plan runs around them. It belongs with the settings work once the basic pieces exist.

## Left to the builder

- Router and libraries on the Go side, and React libraries (state, charts, styling).
- Exact formulas for training load, and the first version of the exercise-to-muscle mapping.
- Database schema details.
- How suggestions are stored as structured data, so the card can be drawn from it.

## Open

Nothing open. Decided: the budget is under about $10 a month. Stage 3 uses one cheap model with good tool calling, chosen with me at build time. Evals (stage 4) set the real default model.

## Calls I made (check these)

- **LLM layer:** a single adapter for OpenAI-compatible APIs, covering OpenRouter and others. A native adapter for another API is added only when someone actually needs it.
- **Docs grow with the code:** each stage updates the README with whatever someone needs to set up that stage, so the docs are never a big job saved for the end.
- **Tool calls:** the app runs every `garmin-mcp` tool call itself, even if a provider could call remote MCP servers directly. This keeps the MCP token away from the provider and works the same with any provider.
