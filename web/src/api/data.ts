// Calls to the Go server's Garmin data routes. Responses are checked at this
// boundary, so components can trust the types. A 401 throws UnauthorizedError.

import { UnauthorizedError } from "./errors";

export const syncStates = [
  "not_connected",
  "key_rejected",
  "syncing",
  "throttled",
  "up_to_date",
  "idle",
] as const;

export type SyncState = (typeof syncStates)[number];

export type Status = {
  state: SyncState;
  /** RFC 3339 time of the next try while throttled. */
  retryAt: string | null;
  /** RFC 3339 time of the last finished sync. */
  lastSyncAt: string | null;
  skippedItems: number;
  /** Data kinds Garmin doesn't offer for this account. */
  unavailable: string[];
  /** Stored activities per type key. */
  counts: Record<string, number>;
  /** Stored days per health kind. */
  health: Record<string, number>;
  splits: { done: number; total: number };
  /** Day (YYYY-MM-DD) of the oldest activity; empty if none. */
  historyFrom: string;
};

export type Activity = {
  id: number;
  day: string;
  type: string;
  name: string;
  distanceM: number;
  durationS: number;
};

export type Split = {
  index: number;
  distanceM: number;
  durationS: number;
  avgHR: number;
  partial: boolean;
};

// Only same-origin requests carry the session cookie.
const credentials = "same-origin";

const statusUnauthorized = 401;

function unexpectedStatus(path: string, response: Response): Error {
  if (response.status === statusUnauthorized)
    return new UnauthorizedError(path);
  return new Error(`${path}: unexpected status ${response.status}`);
}

function unexpectedResponse(path: string): Error {
  return new Error(`${path}: unexpected response`);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function isNumberRecord(value: unknown): value is Record<string, number> {
  return (
    isRecord(value) && Object.values(value).every((n) => typeof n === "number")
  );
}

function isStringOrNull(value: unknown): value is string | null {
  return value === null || typeof value === "string";
}

function isState(value: unknown): value is SyncState {
  return syncStates.some((state) => state === value);
}

function isStatus(value: unknown): value is Status {
  return (
    isRecord(value) &&
    isState(value.state) &&
    isStringOrNull(value.retryAt) &&
    isStringOrNull(value.lastSyncAt) &&
    typeof value.skippedItems === "number" &&
    Array.isArray(value.unavailable) &&
    value.unavailable.every((kind) => typeof kind === "string") &&
    isNumberRecord(value.counts) &&
    isNumberRecord(value.health) &&
    isRecord(value.splits) &&
    typeof value.splits.done === "number" &&
    typeof value.splits.total === "number" &&
    typeof value.historyFrom === "string"
  );
}

function isActivity(value: unknown): value is Activity {
  return (
    isRecord(value) &&
    typeof value.id === "number" &&
    typeof value.day === "string" &&
    typeof value.type === "string" &&
    typeof value.name === "string" &&
    typeof value.distanceM === "number" &&
    typeof value.durationS === "number"
  );
}

function isSplit(value: unknown): value is Split {
  return (
    isRecord(value) &&
    typeof value.index === "number" &&
    typeof value.distanceM === "number" &&
    typeof value.durationS === "number" &&
    typeof value.avgHR === "number" &&
    typeof value.partial === "boolean"
  );
}

function isListOf<T>(
  isItem: (item: unknown) => item is T,
): (value: unknown) => value is T[] {
  return (value): value is T[] => Array.isArray(value) && value.every(isItem);
}

async function getJson<T>(
  path: string,
  isValid: (value: unknown) => value is T,
): Promise<T> {
  const response = await fetch(path, { credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
  const body: unknown = await response.json();
  if (!isValid(body)) throw unexpectedResponse(path);
  return body;
}

async function post(path: string): Promise<void> {
  const response = await fetch(path, { method: "POST", credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
}

/** Sync state, progress and what is stored so far. */
export function getStatus(): Promise<Status> {
  return getJson("/api/data/status", isStatus);
}

/** The latest activities, newest first. */
export function getActivities(): Promise<Activity[]> {
  return getJson("/api/data/activities", isListOf(isActivity));
}

/** The computed splits of one run; empty if it has none. */
export function getSplits(activityId: number): Promise<Split[]> {
  return getJson(
    `/api/data/activities/${activityId}/splits`,
    isListOf(isSplit),
  );
}

/** Asks the worker to sync now. */
export function refresh(): Promise<void> {
  return post("/api/data/refresh");
}

/** Asks the worker to fetch one more year of history. */
export function fetchYear(): Promise<void> {
  return post("/api/data/fetch-year");
}
