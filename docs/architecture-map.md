# Architecture map: tables, routes, tools

A picture of how the app fits together, as built at the end of stage 3d,
with the code in one package per feature (refactor of 2026-12-14).
The diagrams are Mermaid: they render on GitHub and in the IDE's Markdown
preview.

## 1. The big picture

```mermaid
flowchart LR
    page["Web page<br/>(React)"]
    server["Go server<br/>/api/* routes"]
    turn["Chat turn<br/>(model + tools)"]
    sync["Garmin sync"]
    embedder["Embed worker<br/>(background)"]
    splitter["About-me splitter<br/>(background)"]
    db[("SQLite")]
    garmin["Garmin Connect"]
    llm["LLM provider<br/>chat API"]
    emb["LLM provider<br/>embeddings API"]

    page -- "HTTP + cookie" --> server
    server --> turn
    server --> sync
    server --> db
    turn -- "messages, tool calls" --> llm
    turn -- "tool reads/writes" --> db
    turn -- "search_past query" --> emb
    sync --> garmin
    sync --> db
    embedder -- "pending pieces" --> emb
    embedder --> db
    splitter --> llm
    splitter --> db
```

## 2. Packages

Each feature package owns its tables, its routes and its tools. `main.go`
starts the features, hands their routes to the server and stops them before
the database closes.

| Package | Tables it owns | Routes | Tools | Background work |
|---|---|---|---|---|
| `activities` | `activities`, `activity_files`, `splits` | `GET /api/data/activities`, `…/activities/{id}/splits`, `…/activity-count` | `list_activities`, `get_activity` | — (the sync calls it) |
| `health` | `health_days` | `GET /api/data/health-count` | `get_sleep`, `get_daily`, `get_hrv`, `get_vo2max` | daily health data |
| `syncer` | `sync_log`, `sync_log_detail`, `fetch_history` | `/api/data/sync-status`, `…/sync`, `…/sync/stop`, `…/fetch-history`, `…/activities/{id}/refresh` | — | Garmin sync worker (syncs, fetch history, run refreshes) |
| `chats` | `chats`, `messages` | `/api/chats*` | `get_chat` | chat turns, live streams |
| `memories` | `about_me`, `memories`, `memory_archive` | `/api/memory*` | `remember`, `forget`, `get_about_me_history` | about-me splitter |
| `history` | `documents` | `GET /api/history/status` | — | embedder |
| `search` | — (reads `documents` and `messages`) | — | `search_past` | — |
| `errorlog` | `errors` | — | — | — |

Shared packages: `server` (open routes, login check, handler helpers), `auth`
(login, sessions), `db` (open, migrations, query helpers), `llmtools` (tool
registry), `llmconnector` and `garminconnector` (API clients), `config`,
`formatters`.

Known exceptions to "only the owner writes its tables" are in
`docs/future-issues.md`: chat writes `memories` and `memory_archive` (in the
same transaction as its tool row) and sets `errors.link_id`.

## 3. Tables

Four groups. Lines are links between rows (the column that points to the
other table is written on the line).
`sync_log` also keeps the old `syncs` columns `from_day`, `to_day`,
`activities`, `health_days` and `splits`; the syncer leaves them at their
defaults, so they are left out below.

```mermaid
erDiagram
    %% Garmin data
    activities ||--o{ splits : "activity_id"
    activities ||--o| activity_files : "activity_id (no foreign key: a file outlives its run)"
    activities {
        bigint id PK
        text start_local
        text day
        text type_key
        text name
        real distance_m
        real duration_s
        real avg_hr
        text raw "full Garmin JSON"
    }
    activity_files {
        bigint activity_id PK
        blob file "the FIT file, zipped as Garmin sends it; NULL when Garmin rejected the download"
        text downloaded_at
    }
    splits {
        bigint activity_id FK
        int idx
        real distance_m
        real duration_s
        real avg_hr
        real elev_gain_m
    }
    health_days {
        text type "sleep, daily, hrv, vo2max..."
        text day
        text raw "full Garmin JSON"
    }
    sync_log {
        int id PK
        text started_at
        text ended_at
        bigint duration_ms
        text trigger "server_start, app_open, timer, refresh, new_chat, throttle_retry, fetch_history, activity_refresh"
        bool catchup
        text outcome
        bigint error_id FK
    }
    sync_log_detail {
        bigint sync_id PK
        text item_type PK "sleep, daily, hrv, vo2max, activities"
        bool success
        bool retry
    }
    fetch_history {
        bigint fetch_history_id PK "request time, ms since 1970"
        text item_type PK
        text from_day
        text to_day
        text checkpoint "next day to fetch"
        text ended_at "NULL while unfinished"
    }
    errors {
        int id PK
        text at
        text type "sync, model, tool, embedding"
        bigint link_id
        text code
        text message
    }
    sync_log }o--o| errors : "error_id"
    sync_log ||--o{ sync_log_detail : "sync_id"

    %% Chats
    chats ||--o{ messages : "chat_id"
    chats {
        int id PK
        text title
        text started_at
        text last_message_at
    }
    messages {
        int id PK
        bigint chat_id FK
        int seq
        text role "user, assistant, tool"
        text content
        text tool_calls
        text tool_name
        text tool_args
        bool is_error
        bigint error_id FK
        text created_at
    }
    messages }o--o| errors : "error_id"

    %% Memory
    about_me ||--o{ memories : "about_me_id"
    about_me {
        int id PK
        text text "one version of my about-me block"
        text created_at
        text split_status
    }
    memories {
        int id PK
        text key
        text type "fact, coach_note"
        text source "block or chat"
        text text
        text reason "why it was saved"
        bigint message_id FK
        text date
        bool approx
    }
    memories }o--o| messages : "message_id"
    memory_archive {
        int id PK
        text key
        text type
        text source
        text text
        text reason "why it was saved"
        text archived_at
        text archived_by "model or me"
        text archive_reason "why it was replaced or removed"
        bigint replaced_by_message_id FK
    }
    memory_archive }o--o| messages : "replaced_by_message_id"

    %% Past search
    documents {
        int id PK
        text type "user_message, model_reply, memory_archive"
        text date "local YYYY-MM-DD HH:MM:SS"
        bool approx
        text text
        bigint link_id "messages.id or memory_archive.id"
        blob embedding
        text embedding_model
        text embedded_at "empty = pending"
    }
    documents }o--|| messages : "link_id (user_message, model_reply)"
    documents }o--|| memory_archive : "link_id (memory_archive)"
```

- **`memories`** holds current entries, shared by all chats; all of them go into every prompt.
- **`memory_archive`** holds old versions: when an entry is replaced,
  forgotten or edited on the Memory page, the old row is copied here.
- **`documents`** holds the searchable copy of each piece, with its
  embedding. `search_past` reads only this table (plus `messages` to find a
  piece's chat).

## 4. What writes a searchable piece

```mermaid
flowchart TD
    you["I send a message"] --> m1["messages row (role user)"]
    m1 --> d1["documents: user_message"]
    final["Model's final reply<br/>(text, no tool calls, not an error)"] --> m2["messages row (role assistant)"]
    m2 --> d2["documents: model_reply"]
    change["remember replaces / forget /<br/>Memory page edit or delete"] --> old["old memories row"]
    old --> a["memory_archive row"]
    a --> d3["documents: memory_archive"]

    d1 & d2 & d3 -. "same transaction<br/>as the source row" .-> pend(["piece is pending<br/>(no embedding yet)"])
    pend --> w["Embed worker wakes"]
    w -- "batches of 100, oldest first" --> api["embeddings API"]
    api -- "vectors" --> done(["documents.embedding saved"])
    api -- "failure" --> err["errors row (type embedding),<br/>round stops, next wake retries"]
```

In-between text written alongside tool calls ("Let me check your sleep…")
and tool rows are never pieces.

## 5. A chat turn and its tools

```mermaid
sequenceDiagram
    participant P as Web page
    participant S as Server
    participant M as Model (chat API)
    participant T as Tools
    participant DB as SQLite
    participant E as Embeddings API

    P->>S: POST /api/chats/{id}/messages
    S->>DB: save user message (+ user_message piece)
    S->>M: prompt (rules + memory) + chat so far + tool list
    loop until a reply with no tool calls
        M->>S: tool call(s)
        S->>T: Run(chat id, name, arguments)
        alt Garmin data tools
            T->>DB: activities, splits, health_days
        else memory tools
            T->>DB: memories, memory_archive, about_me
        else search_past
            T->>E: embed the query
            T->>DB: documents (current chat left out)
        else get_chat
            T->>DB: chats, messages
        end
        T-->>S: result JSON
        S->>DB: save tool row
        S->>M: tool result
    end
    M->>S: final reply
    S->>DB: save reply (+ model_reply piece)
    S-->>P: live stream: GET /api/chats/{id}/stream
```

### Tools the model can call

| Tool | Reads / writes |
|---|---|
| `list_activities`, `get_activity` | `activities`, `splits` |
| `get_sleep`, `get_daily`, `get_hrv`, `get_vo2max` | `health_days` |
| `remember` | writes `memories`; a replaced entry goes to `memory_archive` + `documents` |
| `forget` | removes from `memories`; old entry goes to `memory_archive` + `documents` |
| `get_about_me_history` | `about_me` |
| `search_past` | embeddings API, then `documents` (+ `messages` for the chat id) |
| `get_chat` | `chats`, `messages` |

## 6. HTTP routes

Everything under `/api/` except login and logout needs the login cookie.

| Route | What it does | Tables |
|---|---|---|
| `GET /healthz` | is the server up | — |
| `POST /api/login`, `POST /api/logout` | log in / out (cookie) | — |
| `GET /api/check-auth` | am I logged in | — |
| `GET /api/data/sync-status` | sync state, retry time, end of the last successful sync | `sync_log`, `sync_log_detail` |
| `GET /api/data/activity-count` | stored activities per type, runs with splits | `activities`, `splits` |
| `GET /api/data/health-count` | stored days per health type | `health_days` |
| `GET /api/data/activities` | activity list | `activities` |
| `GET /api/data/activities/{id}/splits` | one activity's splits | `splits` |
| `POST /api/data/sync`, `POST /api/data/sync/stop` | start / stop a sync | Garmin → data tables |
| `POST /api/data/fetch-history` | start (`{from}`) or resume (`{resume: true}`) a fetch history; 409/401/403/400 answer `{error, code}` | `fetch_history`, `sync_log`; Garmin → data tables |
| `POST /api/data/activities/{id}/refresh` | queue a full refresh of one run (its day's list and its file again); 202, or 400/409/401/403 `{error, code}` | `sync_log` (trigger `activity_refresh`); Garmin → `activities`, `activity_files`, `splits` |
| `GET /api/chats` | chat list | `chats` |
| `POST /api/chats` | start a chat with a first message | `chats`, `messages`, `documents` |
| `GET /api/chats/status` | is a model set up (`llm_connected`) | — |
| `GET /api/chats/{id}` | one chat's messages | `chats`, `messages` |
| `POST /api/chats/{id}/messages` | send a message, starts a turn | `messages`, `documents` |
| `GET /api/chats/{id}/stream` | live updates of a running turn | — |
| `GET /api/memory` | about-me block and all entries | `about_me`, `memories` |
| `GET /api/memory/me/versions` | old about-me versions | `about_me` |
| `PUT /api/memory/me` | save the about-me block (then split) | `about_me`, `memories` |
| `POST /api/memory/me/split` | run the split again | `about_me`, `memories` |
| `PUT /api/memory/{id}` | edit an entry | `memories`, `memory_archive`, `documents` |
| `DELETE /api/memory/{id}` | delete an entry | `memories`, `memory_archive`, `documents` |
| `GET /api/history/status` | embedding progress (by hand, curl) | `documents` |
| `/` | the built React page | — |
