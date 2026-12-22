// Calls to the Go server's Garmin data routes. Responses are checked at this
// boundary, so components can trust the types. A 401 throws UnauthorizedError.

import {
  credentials,
  getJson,
  isListOf,
  isRecord,
  postJson,
  unexpectedStatus,
} from "./http";

export const syncStates = [
  "not_connected",
  "idle",
  "syncing",
  "throttled",
  "key_rejected",
  "permissions_error",
] as const;

export type SyncState = (typeof syncStates)[number];

export type Status = {
  state: SyncState;
  /** RFC 3339 time of the next try while throttled. */
  retryAt: string | null;
  /** RFC 3339 end time of the last sync in which every type succeeded. */
  lastSyncAt: string | null;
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
    isStringOrNull(value.lastSyncAt)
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

export type SyncTrigger = "app_open" | "timer" | "refresh" | "new_chat";

/** The sync worker's state and when the last sync succeeded. */
export function getStatus(): Promise<Status> {
  return getJson("/api/data/sync-status", isStatus);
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

/** Asks the worker to sync now, and says why. */
export async function sync(trigger: SyncTrigger): Promise<void> {
  const path = "/api/data/sync";
  const response = await postJson(path, { trigger });
  if (!response.ok) throw unexpectedStatus(path, response);
}

/** Stops the running sync; the next sync picks up where it stopped. */
export async function stopSync(): Promise<void> {
  const path = "/api/data/sync/stop";
  const response = await fetch(path, { method: "POST", credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
}

/**
 * Asks the server to fully refresh run id (202). A refusal with a code (also
 * a 401 for the Garmin key) throws a plain Error with the server's text, so
 * it isn't taken for a lost session; any other status throws as usual.
 */
export async function refreshActivity(id: number): Promise<void> {
  const path = `/api/data/activities/${id}/refresh`;
  const response = await fetch(path, { method: "POST", credentials });
  if (response.ok) return;
  const body: unknown = await response.json().catch(() => null);
  if (
    isRecord(body) &&
    typeof body.error === "string" &&
    typeof body.code === "string"
  ) {
    throw new Error(body.error);
  }
  throw unexpectedStatus(path, response);
}

const fetchHistoryCodes = [
  "history_running",
  "nothing_to_resume",
  "throttled",
  "key_rejected",
  "permissions_error",
  "not_connected",
  "sync_queued",
  "bad_date",
] as const;

export type FetchHistoryCode = (typeof fetchHistoryCodes)[number];

/** The server refused a fetch history (or its date); message is the server's text. */
export class FetchHistoryError extends Error {
  readonly code: FetchHistoryCode;

  constructor(message: string, code: FetchHistoryCode) {
    super(message);
    this.name = "FetchHistoryError";
    this.code = code;
  }
}

function isFetchHistoryCode(value: unknown): value is FetchHistoryCode {
  return fetchHistoryCodes.some((code) => code === value);
}

/**
 * Starts a fetch history from the day from (YYYY-MM-DD), or resumes the last
 * one; from is ignored when resuming. A refusal with a known code (also a
 * 401 for the Garmin key) throws FetchHistoryError, so it isn't taken for a
 * lost session.
 */
export async function fetchHistory(
  from: string,
  resume: boolean,
): Promise<void> {
  const path = "/api/data/fetch-history";
  const response = await postJson(path, { from, resume });
  if (response.ok) return;
  const body: unknown = await response.json().catch(() => null);
  if (
    isRecord(body) &&
    typeof body.error === "string" &&
    isFetchHistoryCode(body.code)
  ) {
    throw new FetchHistoryError(body.error, body.code);
  }
  throw unexpectedStatus(path, response);
}
