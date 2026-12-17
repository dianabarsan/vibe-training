// Calls to the Go server's API. Components use these instead of fetch.

/**
 * "unexpected" is any other HTTP answer (bad request, server error, ...).
 * A network failure is not a result: login rejects instead.
 */
export type LoginResult = "ok" | "wrong" | "limited" | "unexpected";

// Only same-origin requests carry the session cookie; the API never runs
// on another origin.
const credentials = "same-origin";

const statusUnauthorized = 401;
const statusTooManyRequests = 429;

function unexpected(path: string, response: Response): Error {
  return new Error(`${path}: unexpected status ${response.status}`);
}

/** Reports whether the browser holds a valid session. */
export async function checkAuth(): Promise<boolean> {
  const path = "/api/check-auth";
  const response = await fetch(path, { credentials });
  if (response.ok) return true;
  if (response.status === statusUnauthorized) return false;
  throw unexpected(path, response);
}

/** Tries the password; on "ok" the server has set the session cookie. */
export async function login(password: string): Promise<LoginResult> {
  const path = "/api/login";
  const response = await fetch(path, {
    method: "POST",
    credentials,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ password }),
  });
  if (response.ok) return "ok";
  if (response.status === statusUnauthorized) return "wrong";
  if (response.status === statusTooManyRequests) return "limited";
  return "unexpected";
}

/** Ends the session. */
export async function logout(): Promise<void> {
  const path = "/api/logout";
  const response = await fetch(path, { method: "POST", credentials });
  if (!response.ok) throw unexpected(path, response);
}
