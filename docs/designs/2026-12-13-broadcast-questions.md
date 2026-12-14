# Broadcast and listening service: open questions

Decided: one broadcast and listening service for every event in the app
(refactor decision 8). Today there are three hand-built versions, and each
behaves differently. The single service has to cover all three, so these
questions come from how they differ.

Write your answer under each question. Ask in chat if a question is unclear.

## How the three work today

All three run inside the server process. The browser's stream
(`GET /api/chats/{id}/stream`, server-sent events) is not one of them: it is
an HTTP connection that a stream handler writes to after hearing chat events.

| | Sender | Listeners | Carries |
|---|---|---|---|
| Chat hub (`internal/chat/hub.go`) | a chat turn | the stream handler of each page open on **that one chat** | the row or turn state |
| Search waker (`search.Embedder.Wake`) | chat after a message, memory after an edit | search's embedder | nothing: "go look" |
| Shutdown (`LiveChats.Closing`) | `main.go` | every stream handler | nothing, once |

## Q1. Events for one thing vs for everyone

The chat hub sends each chat's events only to the streams of that chat. The
waker and shutdown go to every listener. How does a listener say what it wants
to hear?

Answer: each even that gets pushed to the queue has a "key", and listeners also register for listening to specific "keys".

Clarified in chat (2026-12-13): "key" means **event type**. Each event has a
type (for example `user_message`, `tool_response`, `new_activity`). The payload
carries the chat id for chat events, and any other information listeners
filter on. A listener registers for a type and gives a filter function that
runs over the payload to decide whether the event is relevant to it. One listener
can register for several types with one filter (for example, a chat stream
registers for every chat event type, filtered on its chat id).

## Q2. What an event carries

Chat events carry data (a saved message row, or whether a turn is running).
The waker and shutdown carry nothing. What does an event look like?

Answer: can we add a generic payload that takes the type from the emitting entity? use generic type along with key.

## Q3. A listener that falls behind

From Q4 and Q6: every event keeps its order, and a sender never waits. So each
listener gets its own queue, and events go into it in order. When a listener
reads more slowly than events arrive, its queue fills up. The next event then
can't wait (Q6) and can't skip ahead of the ones queued before it (Q4).

The listeners today fall behind for different reasons:

- **A chat stream handler** falls behind when the browser it writes to is
  slow. Today it is dropped after 64 queued events; its browser stream ends,
  the page reconnects and catches up from the database (Q5).
- **Search** falls behind on purpose: each round of embedding takes seconds,
  while new messages and memory edits keep arriving. It doesn't need each
  event, only to know there is new text; when it runs, it embeds everything
  pending in the database. If it were dropped like a chat stream, embedding
  would stop for good.
- **Shutdown** is one event to every listener. A listener that misses it
  keeps its stream open, and shutdown waits for it until the 10-second
  shutdown timeout runs out.

When a listener's queue is full, what should happen?

Answer: 
for chat, dropping after 64 fixes the slowness. 
for search, let's keep the "waker" model. the event that gets broadcast is "new things to search". so we don't actually care if it's slow. when the listener receives a signal, it fires the "embedding" action. if the embedding action is already running, then it skips is. 
shutdown: these are also for chat streams? 

## Q4. Order

Chat rows must arrive in the order they were saved (the hub locks each chat
while saving, so rows go out in sequence). Does every event need to keep its
order, or only some?

Answer: all events keep their order

## Q5. Catching up on what was missed

When a page opens a chat stream, it first gets the saved rows after its resume
point, then live events. The hub takes both under the same lock, so no row is
missed or sent twice between the two. Is catching up part of the broadcast
service, or does each feature do its own?

Answer: for now each feature does its own. 

## Q6. Can a sender be held up?

Today no sender ever waits for a listener: chat turns and memory edits go on
at once. Is that a rule for every event?

Answer: yes. 

## Q7. Where it lives

The service is shared by every feature, like `db` and `llm`. Which package is
it in?

Answer: add a new service called broadcast 
