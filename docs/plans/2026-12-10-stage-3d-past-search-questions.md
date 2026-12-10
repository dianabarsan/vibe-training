# Stage 3d: Past search — open questions

Answer under each question (a letter, "pick", or your own words). Ask anything unclear in chat. Nothing here is decided until you answer.

Already decided (stage 3 design, items 4, 9, 11): `documents` table and its columns; one piece per user message and per final reply; old chat memory entries become `memory_history` pieces; `search_past` returns up to 5 hits above a cutoff, each with `date`, `approx`, `kind`, `text`, `link_id`, `score`; `get_chat` returns text and action lines only; a failed embedding leaves the piece pending, retried on the next message, logged in `errors` (type `embedding`); changing the embedding model blocks chat until every piece is re-embedded, with progress shown; embeddings are BLOBs compared in Go.

Found: OpenRouter has an embeddings endpoint (`POST /api/v1/embeddings`, OpenAI shape), so the same `LLM_BASE_URL` and `LLM_API_KEY` work.

---

## Q1. Chats and memory already stored

Your 3b chats and the 3c `memory_archive` rows have no pieces yet (3c decision 1 already says 3d indexes the archive).

- **A. Index everything already stored** on the first start with 3d: create the pieces for old messages and archive rows, then the same job that re-embeds embeds them (chat shows the progress while it runs). *My pick.*
- **B. Only new messages and archive rows** from now on. Old chats are never found by search.

Answer: we do not have chats currently, just one test chat. we will not consider it. 

## Q2. Embedding model

New setting `EMBEDDING_MODEL`, same base URL and key as chat.

- **A. Default `openai/text-embedding-3-small`** (1536 numbers per piece, about $0.02 per million tokens, so a year of chats costs cents). *My pick.*
- **B. Default `openai/text-embedding-3-large`** (3072 numbers, about 6× the price, a bit better matching).
- **C. A Google model** (`google/gemini-embedding-001`), same provider family as the chat model.

Answer: A.

## Q3. When a piece is embedded

- **A. In the background.** The row and its piece are saved; a small worker (like the 3c split worker) embeds every pending piece, woken by each new piece. The turn never waits. A failed piece stays pending until the next wake (= next message, as decided). *My pick.*
- **B. Inline, before the next model call.** Simpler, but every turn waits for the embeddings call.

Answer: A

## Q4. One embeddings call per piece, or batches

Cost and time are stored per piece (decided). The API accepts many texts in one call but returns only the total tokens and one duration.

- **A. Batches of up to 100 pieces.** Tokens are split between the pieces in proportion to their length; duration likewise. The re-embed of a few thousand pieces takes seconds. *My pick.*
- **B. One call per piece.** Exact cost per piece, but a re-embed of 3,000 pieces is 3,000 calls (minutes).

Answer: A

## Q5. Text of a `memory_history` piece

- **A. The same line the prompt uses:** `easy_target (coach note): Easy pace 6:10/km. Reason: HR falling at the same pace`. Search then matches the key, the text and the reason. *My pick.*
- **B. The text only:** `Easy pace 6:10/km`.

Answer: A

## Q6. Very long replies

User messages are at most 8,000 characters; a final reply can be longer. The embedding model takes about 8,000 tokens.

- **A. Embed the first 8,000 characters**; `documents.text` keeps the full text. *My pick.*
- **B. Embed the whole text**, and fail (error row, piece pending) when it's too long.

Answer: A

## Q7. How the embedding is stored and compared

- **A. float32 numbers, little-endian, in the BLOB; cosine similarity** (score 0 to 1, higher is closer). Only pieces with the current `embedding_model` are searched. *My pick.*
- **B. float64** (twice the size, no gain in matching).

Answer: A

## Q8. The cutoff

Decided: only hits above a score cutoff; evals tune it later.

- **A. A constant in code, first try 0.35** (a typical "related" level for text-embedding-3-small). Changed in code after evals. *My pick.*
- **B. A setting `SEARCH_CUTOFF`**, default 0.35.

Answer: setting SEARCH_CUTOFF. B. 

## Q9. `search_past` arguments

- `query`: text, required.
- `kind`: optional, one of `user_message`, `model_reply`, `memory_history`.
- `from` / `to`: optional dates `YYYY-MM-DD`, local; same rules as the data tools (from ≤ to). Without them: all time.

- **A. As above.** *My pick.*
- **B. Changes:** write them.

Answer: A

## Q10. Hits from the chat you're in

The current chat is already replayed to the model on every call.

- **A. Leave out pieces from the current chat.** Hits are only from other chats and memory history. *My pick.*
- **B. Search everything,** current chat included.

Answer: A with simple search query parameter. 

## Q11. `search_past` result

The decided fields, plus `chat_id` for message hits (so the model can call `get_chat`), and the text cut to 500 characters (get_chat gives the rest). Dates in the decision 7 format of 3c. Score rounded to 2 decimals. Best first.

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

- **A. As above.** *My pick.*
- **B. Changes:** write them.

Answer: A

## Q12. Embedding the query fails

`search_past` embeds the query on each call.

- **A. A tool error with a new code `embed_failed`** and the provider's message; logged in `errors` like other tool errors. *My pick.*
- **B. Reuse `read_failed`.**

Answer: A

## Q13. `get_chat(id)` result

My messages and the final replies, with action lines for tool calls in between (built in Go, same wording as the Chat page: `get_sleep 2026-12-01 – 2026-12-08`, `Saved easy_target: …`). No tool results, no in-between text, no error rows. Oldest first. A cut result keeps the newest (3b decision 19).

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

Unknown id: `not_found`. The current chat: allowed (it's cheap and harmless).

- **A. As above.** *My pick.*
- **B. Changes:** write them.

Answer: A

## Q14. Re-embed progress (answered in chat)

Answer (Diana, in chat): no UI for re-embed progress. After a model change, watch the server logs and use the app when it's done. This changes the design's "chat shows the progress" (item 4).

## Q14b. Is chat still blocked while a re-embed runs?

The server logs the progress (e.g. one line every 100 pieces: "re-embedding: 1200 / 3800") and the end or failure.

- **A. No block.** Chat works during the job; `search_past` only finds pieces already embedded with the new model, so results are thinner until it ends. No status field, no page change. *My pick: you said you'll wait anyway, so a block adds code for nothing.*
- **B. The server refuses new messages** (409 "re-embedding in progress") until the job ends; the page shows the send error as it does other send errors.

Answer: we will not show re-embedding progress at all. changing the embedding model will be infrequent and when we do that it's intentional, and done manually, and requires server restart. the server should log reemberdding progress and we can add an endpoint, but the UI doesn't need to interact with this endpoint at all. 

## Q15. Pieces saved without an LLM key

- **A. Saved pending; embedded at the first start with a key** (same as the 3c split). *My pick.*
- **B. Not saved at all without a key.**

Answer: A. 

## Q16. Chat page action lines for the new tools

- **A.** `search_past "ankle pain"` (with `kind` and dates when given: `search_past "ankle pain" user_message 2026-10-01 – 2026-11-30`) and `get_chat 7`. *My pick.*
- **B. Changes:** write them.

Answer: A

## Q17. Prompt rules (draft, for you to read)

Added to the rules list (3c left search rules for 3d):

```
- When I refer to something from before, or you need my history (injuries, past advice, what I said), call search_past before answering. Use get_chat to read around a hit.
- search_past finds my past messages, your past final replies and old memory entries. It does not search Garmin data; use the data tools for numbers.
- A hit's date is when it was said (approx when worked out). Say when something was said if it matters.
```

- **A. As drafted.** *My pick.*
- **B. Changes:** write them.

Answer: A

## Q18. Tool descriptions (draft, for you to read)

Each tool goes to the model as a name, a description and a JSON schema of its parameters, and each parameter in the schema has its own description. So the tool description should say what the tool does and returns, and each parameter is explained in the schema, not repeated in the description. (The 3c tools `remember` and `forget` do repeat their parameters in both places; see option C.)

**`search_past`**
- Description: "Searches my past chat messages, your past final replies and old memory entries by meaning. Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, text, link_id, chat_id (messages only) and score; 'no matches' when nothing is close."
- Parameters (schema descriptions):
  - `query` (required): "what to look for, in plain words"
  - `kind`: "only this kind: user_message, model_reply or memory_history"
  - `from`: "first day, local YYYY-MM-DD"
  - `to`: "last day, local YYYY-MM-DD"

**`get_chat`**
- Description: "Returns one past chat: my messages, your final replies and action lines for tool calls, oldest first. No tool results; read numbers again with the data tools."
- Parameters (schema descriptions):
  - `id` (required): "chat_id from a search_past hit"

- **A. As drafted.** *My pick.*
- **B. Changes:** write them.
- **C. As drafted, and also trim `remember` and `forget`** (3c decision 36) to the same split: description says what the tool does; parameter rules only in the schema.

Answer: C.

Q14b answered in chat: chat is not blocked during a re-embed; the page doesn't know a re-embed is running. A status endpoint is added now, called by hand and documented in the README.

## Q19. The embedding status endpoint

`GET /api/search/status`, for you to call by hand (curl). Counts are over all pieces:

```json
{
  "model": "openai/text-embedding-3-small",
  "embedded": 1240,
  "pending": 2560,
  "running": true,
  "error": ""
}
```

- `embedded`: pieces embedded with the current model.
- `pending`: pieces not embedded yet with the current model (new, failed, or from the old model).
- `running`: true while the embed worker is working through pieces.
- `error`: the last failure's message, "" when the last run was fine.

- **A. As above.** *My pick: one route covers re-embeds and stuck pending pieces.*
- **B. Changes:** write them.

Answer: A

## Q20. Login for the status endpoint

All `/api/` routes need the session cookie from logging in, which curl doesn't have by default.

- **A. Behind login like every other route.** The README shows how: log in with curl (`curl -c cookies.txt -d '{"password": "..."}' http://localhost:47813/api/login`), then `curl -b cookies.txt http://localhost:47813/api/search/status`. *My pick: no unauthenticated route on a server that may face the internet.*
- **B. Open, no login.** Easier to call; shows only counts and the model name, but anyone who can reach the server can read them.

Answer: A
