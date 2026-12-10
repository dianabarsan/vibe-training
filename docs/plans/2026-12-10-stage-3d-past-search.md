# Stage 3d: Past search — draft decisions

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md` (approved). Stage 3 is four plans: 3a sync and errors (done), 3b chat with data (done), 3c memory (done), **3d past search (this plan)**.

This file collects the 3d decisions made with Diana (2026-12-10). The plan replaces it, keeping this section. Already decided in the stage 3 design (items 4, 9, 11): the `documents` table and its columns; one piece per user message and per final reply; replaced, forgotten or page-edited chat memory entries become `memory_history` pieces (`link_id` → `memory_archive.id`); a failed embedding leaves the piece pending, retried on the next message, logged in `errors` (type `embedding`, `link_id` → the `documents` row); embeddings are BLOBs compared in Go; cost and time stored per piece.

## Decisions

1. **No backfill** (agreed): 3d starts with an empty index. The one test chat and the (empty) `memory_archive` are not indexed; pieces are written from now on.
2. **Embedding model** (agreed): setting `EMBEDDING_MODEL`, default `openai/text-embedding-3-small`, called through `LLM_BASE_URL` with `LLM_API_KEY` (`POST /embeddings`, OpenAI shape).
3. **Embedding runs in the background** (agreed): a row and its piece are saved first; a worker embeds every pending piece, woken by each new piece. The turn never waits. A failed piece stays pending until the next wake.
4. **Batches of up to 100 pieces per call** (agreed): `embed_tokens` and `embed_duration_ms` are split between the pieces of a batch in proportion to their text length.
5. **`memory_history` piece text** (agreed) is the prompt line: `easy_target (coach note): Easy pace 6:10/km. Reason: HR falling at the same pace`.
6. **Long text** (agreed): the first 8,000 characters are embedded; `documents.text` keeps the full text.
7. **Storage and score** (agreed): float32, little-endian, in the BLOB; cosine similarity. Only pieces with the current `embedding_model` are searched.
8. **Cutoff** (agreed): setting `SEARCH_CUTOFF`, default 0.35.
9. **`search_past` arguments** (agreed): `query` (required); `kind` (optional: `user_message`, `model_reply`, `memory_history`); `from` / `to` (optional `YYYY-MM-DD`, local, same rules as the data tools). Without dates: all time.
10. **The current chat is left out** (agreed): one condition in the search query (`kind = 'memory_history' OR messages.chat_id <> ?`). The turn loop passes the chat id to the tool code; the model never sends it.
11. **`search_past` result** (agreed): up to 5 hits, best first; text cut to 500 characters; score rounded to 2 decimals; `chat_id` on message hits; dates `YYYY-MM-DD HH:MM:SS` local.
    ```json
    {
      "hits": [
        {
          "kind": "user_message",
          "date": "2026-11-02 18:20:11",
          "approx": false,
          "text": "My left ankle hurts after the long run",
          "link_id": 412,
          "chat_id": 7,
          "score": 0.61
        },
        {
          "kind": "memory_history",
          "date": "2026-03-01 00:00:00",
          "approx": true,
          "text": "injury_ankle (fact): Left ankle sore since March, no hills",
          "link_id": 3,
          "score": 0.48
        }
      ]
    }
    ```
    No hits above the cutoff: `{"hits": [], "note": "no matches"}`.
12. **A failed query embedding** (agreed) is a tool error with the new code `embed_failed` and the provider's message.
13. **`get_chat(id)` result** (agreed): my messages, final replies and action lines (built in Go with the Chat page's wording), oldest first; no tool results, no in-between text, no error rows. A cut result keeps the newest. Unknown id → `not_found`; the current chat is allowed.
    ```json
    {
      "chat": {
        "id": 7,
        "title": "My left ankle hurts after the long run",
        "started_at": "2026-11-02 18:20:11"
      },
      "messages": [
        {
          "date": "2026-11-02 18:20:11",
          "role": "user",
          "text": "My left ankle hurts after the long run"
        },
        {
          "date": "2026-11-02 18:20:15",
          "role": "action",
          "text": "get_activity 123 (full)"
        },
        {
          "date": "2026-11-02 18:20:19",
          "role": "assistant",
          "text": "Your long run was 21 km at 5:40/km ..."
        }
      ]
    }
    ```
14. **Re-embed after a model change** (agreed, changes design item 4): no UI. Chat is not blocked and the page doesn't know a re-embed is running; `search_past` finds only pieces already embedded with the new model until it ends. Changing the model is a deliberate, manual step with a server restart. The server logs progress (one line every 100 pieces, plus the end or failure). A failed call stops the job (logged, `errors` type `embedding`); it resumes on the next start.
15. **Pieces saved without an LLM key** (agreed) stay pending and are embedded at the first start with a key.
16. **Chat page action lines** (agreed): `search_past "ankle pain"` (plus `kind` and dates when given: `search_past "ankle pain" user_message 2026-10-01 – 2026-11-30`) and `get_chat 7`.
17. **Prompt rules** (agreed), added to the rules list:
    ```
    - When I refer to something from before, or you need my history (injuries, past advice, what I said), call search_past before answering. Use get_chat to read around a hit.
    - search_past finds my past messages, your past final replies and old memory entries. It does not search Garmin data; use the data tools for numbers.
    - A hit's date is when it was said (approx when worked out). Say when something was said if it matters.
    ```
18. **Tool descriptions** (agreed): the description says what the tool does and returns; each parameter is explained only in the schema.
    - `search_past` description: "Searches my past chat messages, your past final replies and old memory entries by meaning. Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, text, link_id, chat_id (messages only) and score; 'no matches' when nothing is close." Schema: `query` (required) "what to look for, in plain words"; `kind` "only this kind: user_message, model_reply or memory_history"; `from` "first day, local YYYY-MM-DD"; `to` "last day, local YYYY-MM-DD".
    - `get_chat` description: "Returns one past chat: my messages, your final replies and action lines for tool calls, oldest first. No tool results; read numbers again with the data tools." Schema: `id` (required) "chat_id from a search_past hit".
    - `remember` and `forget` (3c decision 36) are trimmed the same way: the descriptions keep what the tool does and returns; the parameter rules stay only in their schemas.
19. **Status endpoint** (agreed): `GET /api/search/status`, called by hand and documented in the README:
    ```json
    {
      "model": "openai/text-embedding-3-small",
      "embedded": 1240,
      "pending": 2560,
      "running": true,
      "error": ""
    }
    ```
    `embedded`: pieces embedded with the current model; `pending`: pieces not yet embedded with it (new, failed or old model); `running`: the worker is working; `error`: the last failure's message, "" when the last run was fine.
20. **The status endpoint needs login** (agreed), like every other route. The README shows logging in with curl and calling it with the cookie.
