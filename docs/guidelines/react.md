# React guidelines (client)

These rules apply to everything under `web/`. Reviewers check every change against them.

## Layout

- `web/src/` is organized by feature, not by file type: `features/login/`, later `features/dashboard/`, `features/suggestion/`, and so on. Each feature folder holds its components, hooks, API calls and tests together.
- `web/src/api/` holds the shared `fetch` wrapper and API types. Components never call `fetch` directly.
- `web/src/components/` holds small shared UI pieces used by two or more features. A piece moves there only once a second feature needs it.
- One component per file, named after the component (`LoginForm.tsx`). Tests sit next to the code (`LoginForm.test.tsx`).

## TypeScript

- `strict: true`, plus `noUncheckedIndexedAccess`. No `any`. Use `unknown` and narrow it.
- API responses are typed in `web/src/api/` and checked at the boundary. Don't sprinkle `as` casts through components.
- Prefer union types for state (`"loading" | "loggedIn" | "loggedOut"`) over several booleans that can contradict each other.

## Components

- Function components and hooks only, on React 19.3 or newer.
- **React Compiler is on** (`babel-plugin-react-compiler` in the Vite config). It handles memoization, so don't write `useMemo`, `useCallback` or `memo` by hand unless a measured performance problem needs it. Say so in a comment when you do.
- Keep components small. If a component fetches data *and* draws a complicated screen, split it into a container (data) and a presentational component (props in, markup out).
- State lives as low as possible, lifted only when two components need it. No global state library until a real need shows up. Explain it in the commit when one is added.
- **Forms use Actions:** `<form action={…}>` with `useActionState` for the result and pending state, and `useFormStatus` for submit buttons. Don't hand-roll `onSubmit` plus `isLoading` state.
- **Fetching data:** no `useEffect` + `fetch` + `useState` for server data. Small one-off checks (like "am I logged in?" at startup) may use the `use` hook with Suspense. Once screens show server data that needs caching or refreshing (dashboards, from stage 3), use TanStack Query. It handles loading, errors, retries and stale data.
- `useEffect` is only for syncing with something outside React (timers, subscriptions, browser APIs). It isn't for computing values from props or state, or for fetching. Use `useEffectEvent` for logic inside an effect that shouldn't re-run it. Every effect cleans up after itself.
- **Loading and errors:** `<Suspense>` boundaries show loading states, and an error boundary at the app root (plus around risky areas) shows a friendly error instead of a blank page. Every async action shows loading, success and error. A failed request never leaves the screen silently stuck.
- Pass `ref` as a normal prop. Don't use `forwardRef`, which isn't needed any more.

## Accessibility and phone use

- **Real elements:** `<button>` for actions, `<a>` for navigation, `<label>` on every input. No clickable `<div>`s.
- **Keyboard:** everything works with the keyboard alone (Enter submits forms, focus is visible).
- **Phone first:** usable on a phone screen first (the app is mostly used on a phone), with tap targets at least 44×44 px.
- **Status messages:** errors and status updates are announced (`role="alert"` or `aria-live`).

## Style

- **Tooling:** ESLint (`typescript-eslint` recommended-type-checked, `eslint-plugin-react-hooks` 7+ with the `recommended-latest` preset, which includes the React Compiler rules, and `jsx-a11y`) and Prettier. Both must pass with no warnings. Don't disable a rule inline without a comment saying why.
- **Naming:** components in `PascalCase`, hooks start with `use`, everything else in `camelCase`. Names say what something *is* or *does* (`isSubmitting`, not `flag`).
- **Wrapped calls and literals:** when a call, parameter list or object literal doesn't fit on one line, put each argument, parameter or property on its own line, so it's clear which value goes where. Never wrap partway through a list.
- **JSON in code:** a JSON literal in a string or fixture file is written one value per line with 2-space indents, the way `JSON.stringify(value, null, 2)` prints it. An object with a single key may stay on one line (`{"error": "slow"}`), and so may JSON compared byte for byte or sent to the model as exact text.
- **Values:** no magic strings or numbers repeated across files. Put them in a named constant next to where they belong.
- **Comments:** explain *why*, not *what*.

## Dependencies

- Each new npm package needs a reason in the commit message, and a check that it's maintained and not huge. Prefer the platform (`fetch`, `Intl`, CSS) over a library.
- **Supply chain:** `package-lock.json` is committed, installs use `npm ci` (never `npm install` in builds), and versions are pinned exactly (`save-exact=true` in `web/.npmrc`). npm has had several worm attacks on popular packages, so upgrades are deliberate commits, not side effects.

## Testing

- **Write the test first.** Every behavior in the plan has a test, and every bug fix starts with a test that reproduces it.
- **Vitest + Testing Library.** Test what the user sees and does: find elements by role and label text (`getByRole("button", { name: "Log in" })`), act with `userEvent`, check visible results. Never test implementation details (state values, internal function calls, CSS classes).
- **API mocks:** mock the API layer (`web/src/api/`) in component tests, never `fetch` inside components. The API layer itself has its own tests against a mocked `fetch`.
- **Every screen state is tested:** loading, success, empty, and each error the API can return.
- **Coverage:** `npm test -- --coverage` runs on every check, and stays at **95% or more** of lines, statements, functions and branches in `web/src/` (`web/vite.config.ts` enforces it). Tests run without the React Compiler, so coverage measures our code and not the compiler's generated cache checks. Coverage is a smoke alarm, not the goal.

## Commands

- `make lint`: `cd web && npm run lint && npm run format:check && npm run typecheck`
- `make test`: `cd web && npm test -- --coverage`
