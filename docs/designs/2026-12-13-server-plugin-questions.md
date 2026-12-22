# Server plug-in: open questions

Decided: features are plugged into the server with a hand-written list, and
adding a feature adds one entry to it (refactor decision 4). The code must make
that convention clear.

Write your answer under each question. Ask in chat if a question is unclear.

## Q1. Where does the list live?

Today the server's routes are built inside `server.New`
(`internal/server/server.go`), and the services are built in
`cmd/vibe-training/main.go`.

Answer: we plug them into server.go as dependencies. each feature is a service that looks the same (exports the same things)

Claude (2026-12-13): two ways to read "as dependencies", and they differ a
lot. (a) One `server.New` parameter per feature: that is today's shape, and
30 features means 30 parameters plus a change to every test call. (b) One
parameter that is the list of features, all the same type: adding a feature
adds an entry to the list, and `server.New` doesn't change. Which do you
mean? 

Answer: Second. 

## Q2. What does a feature hand to the server?

Today each area gives the server handler methods, and `server.New` maps each
`"METHOD /path"` to a handler in one route map.

Answer:that remains ok. 

## Q3. Login check

Today every feature route is wrapped in `requireLogin` by `server.New`. Only
`/healthz`, `POST /api/login` and `POST /api/logout` are open. Unknown `/api/`
paths also need a login, so logged-out visitors can't probe which paths exist.

Who decides whether a feature's route needs a login: the server for all
routes, or each feature for its own?

Answer: is there a way to add middleware? 

Claude (2026-12-13): yes, and the login check already is one. In Go a
middleware is a function that takes a handler and returns a handler that
runs some code first: `requireLogin(handler)` checks the session cookie and
answers 401, or calls `handler`. `server.New` wraps every feature route in it
today. So the question stays: who wraps a feature's routes in
`requireLogin`, the server for every route, or each feature for its own?

Answer: server wraps everything (chat, 2026-12-13). A feature never calls
`requireLogin` itself; the server wraps every route a feature hands it. server for every route. 

## Q4. Making the convention clear

What should someone reading the code see that tells them "to add a feature,
add it to this list"?

Answer:we document it

## Q5. Tests

Today every server test calls `server.New` with every service (29 calls). With
the list, what should a test for one feature set up?

Answer: you mean testing one feature route? 

Claude (2026-12-13): yes. For example a test of `PUT /api/memory/{id}`.
Today it builds the whole server with a fake for every service (data, chat,
memory, search), even though only memory is used, and log in first. What
should a test of one feature's routes build?

Answer: the server with a list holding only that feature (chat, 2026-12-13).
The server still adds the login check, so the test logs in first; other
features' routes are absent and answer 404. 

## Q6. Shared pieces handlers use

Handlers share helpers in `internal/server`: `writeJSON`, `writeError`, body
size limits, the user's time zone (`cfg.Location`). Once handlers move into
feature packages, they still need these.

Where should those shared helpers live?

Answer: a helper package
