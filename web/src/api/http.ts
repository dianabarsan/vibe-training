// Shared helpers for the API modules: requests that carry the session cookie,
// and checks that turn unknown JSON into typed values. A 401 throws
// UnauthorizedError, so the query client can end the session.

import { UnauthorizedError } from "./errors";

// Only same-origin requests carry the session cookie.
export const credentials = "same-origin";

const statusUnauthorized = 401;

export function unexpectedStatus(path: string, response: Response): Error {
  if (response.status === statusUnauthorized)
    return new UnauthorizedError(path);
  return new Error(`${path}: unexpected status ${response.status}`);
}

export function unexpectedResponse(path: string): Error {
  return new Error(`${path}: unexpected response`);
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

export function isListOf<T>(
  isItem: (item: unknown) => item is T,
): (value: unknown) => value is T[] {
  return (value): value is T[] => Array.isArray(value) && value.every(isItem);
}

/** GETs path and returns the JSON body, still unchecked. */
export async function getBody(path: string): Promise<unknown> {
  const response = await fetch(path, { credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
  return response.json();
}

/** GETs path and checks the JSON body with isValid. */
export async function getJson<T>(
  path: string,
  isValid: (value: unknown) => value is T,
): Promise<T> {
  const body = await getBody(path);
  if (!isValid(body)) throw unexpectedResponse(path);
  return body;
}

/** POSTs body as JSON and returns the response, whatever its status. */
export function postJson(path: string, body: unknown): Promise<Response> {
  return fetch(path, {
    method: "POST",
    credentials,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}
