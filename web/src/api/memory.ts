// Calls to the Go server's memory routes. The server sends snake_case JSON; it
// is checked and turned into camelCase types here, so components can trust
// them. A 401 throws UnauthorizedError.

import { RefusedError } from "./chats";
import {
  credentials,
  getBody,
  isRecord,
  unexpectedResponse,
  unexpectedStatus,
} from "./http";

const splitStatuses = ["pending", "done", "failed"] as const;

export type SplitStatus = (typeof splitStatuses)[number];

const memoryTypes = ["fact", "coach_note"] as const;

export type MemoryType = (typeof memoryTypes)[number];

/** An entry the split made from the about-me block. */
export type BlockEntry = {
  id: number;
  key: string;
  text: string;
  /** Local "YYYY-MM-DD HH:MM:SS"; null when the entry has no date. */
  date: string | null;
  approx: boolean;
};

/** An entry saved from chat (or edited on the page). */
export type ChatEntry = BlockEntry & {
  type: MemoryType;
  reason: string;
};

export type AboutMe = {
  id: number;
  text: string;
  /** Local "YYYY-MM-DD HH:MM:SS". */
  createdAt: string;
  splitStatus: SplitStatus;
  /** The failure's message; empty unless splitStatus is "failed". */
  splitError: string;
  entries: BlockEntry[];
};

export type Memory = {
  /** Null before the first save. */
  aboutMe: AboutMe | null;
  chatEntries: ChatEntry[];
};

export type AboutMeVersion = {
  id: number;
  text: string;
  createdAt: string;
};

/** What the page sends when it changes a chat entry (decision 24). */
export type EntryEdit = {
  text: string;
  reason: string;
  /** Empty for no date. */
  date: string;
  approx: boolean;
  archiveReason: string;
};

function isSplitStatus(value: unknown): value is SplitStatus {
  return splitStatuses.some((status) => status === value);
}

function isMemoryType(value: unknown): value is MemoryType {
  return memoryTypes.some((memoryType) => memoryType === value);
}

function toBlockEntry(value: unknown): BlockEntry | null {
  if (
    !isRecord(value) ||
    typeof value.id !== "number" ||
    typeof value.key !== "string" ||
    typeof value.text !== "string" ||
    (value.date !== null && typeof value.date !== "string") ||
    typeof value.approx !== "boolean"
  )
    return null;
  return {
    id: value.id,
    key: value.key,
    text: value.text,
    date: value.date,
    approx: value.approx,
  };
}

function toChatEntry(value: unknown): ChatEntry | null {
  const entry = toBlockEntry(value);
  if (
    entry === null ||
    !isRecord(value) ||
    !isMemoryType(value.type) ||
    typeof value.reason !== "string"
  )
    return null;
  return { ...entry, type: value.type, reason: value.reason };
}

/** Converts every item, or returns null if any one is refused. */
function toList<T>(
  value: unknown,
  convert: (item: unknown) => T | null,
): T[] | null {
  if (!Array.isArray(value)) return null;
  const items = value.map(convert);
  return items.every((item) => item !== null) ? items : null;
}

function toAboutMe(value: unknown): AboutMe | null {
  if (
    !isRecord(value) ||
    typeof value.id !== "number" ||
    typeof value.text !== "string" ||
    typeof value.created_at !== "string" ||
    !isSplitStatus(value.split_status) ||
    typeof value.split_error !== "string"
  )
    return null;
  const entries = toList(value.entries, toBlockEntry);
  if (entries === null) return null;
  return {
    id: value.id,
    text: value.text,
    createdAt: value.created_at,
    splitStatus: value.split_status,
    splitError: value.split_error,
    entries,
  };
}

function toMemory(value: unknown): Memory | null {
  if (!isRecord(value)) return null;
  const chatEntries = toList(value.chat_entries, toChatEntry);
  if (chatEntries === null) return null;
  if (value.about_me === null) return { aboutMe: null, chatEntries };
  const aboutMe = toAboutMe(value.about_me);
  return aboutMe === null ? null : { aboutMe, chatEntries };
}

function toVersion(value: unknown): AboutMeVersion | null {
  if (
    !isRecord(value) ||
    typeof value.id !== "number" ||
    typeof value.text !== "string" ||
    typeof value.created_at !== "string"
  )
    return null;
  return { id: value.id, text: value.text, createdAt: value.created_at };
}

/** All memory: the about-me block with its entries, and the chat entries. */
export async function getMemory(): Promise<Memory> {
  const path = "/api/memory";
  const memory = toMemory(await getBody(path));
  if (memory === null) throw unexpectedResponse(path);
  return memory;
}

/** Every saved version of the about-me block, newest first. */
export async function getVersions(): Promise<AboutMeVersion[]> {
  const path = "/api/memory/me/versions";
  const body = await getBody(path);
  const versions = isRecord(body) ? toList(body.versions, toVersion) : null;
  if (versions === null) throw unexpectedResponse(path);
  return versions;
}

function sendJson(
  method: string,
  path: string,
  body: unknown,
): Promise<Response> {
  return fetch(path, {
    method,
    credentials,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

/** Saves text as the newest about-me version; the server then splits it. */
export async function saveAboutMe(text: string): Promise<void> {
  const path = "/api/memory/me";
  const response = await sendJson("PUT", path, { text });
  if (!response.ok) throw unexpectedStatus(path, response);
}

/** Splits the newest about-me version again after a failed split. */
export async function splitAgain(): Promise<void> {
  const path = "/api/memory/me/split";
  const response = await fetch(path, { method: "POST", credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
}

/** Changes a chat entry. A failed check throws RefusedError with its message. */
export async function updateEntry(id: number, edit: EntryEdit): Promise<void> {
  const path = `/api/memory/${id}`;
  const response = await sendJson("PUT", path, {
    text: edit.text,
    reason: edit.reason,
    date: edit.date,
    approx: edit.approx,
    archive_reason: edit.archiveReason,
  });
  if (response.ok) return;
  if (response.status === 400) {
    const body: unknown = await response.json().catch(() => null);
    if (isRecord(body) && typeof body.error === "string")
      throw new RefusedError(path, body.error);
  }
  throw unexpectedStatus(path, response);
}

/** Removes a chat entry. */
export async function deleteEntry(id: number): Promise<void> {
  const path = `/api/memory/${id}`;
  const response = await fetch(path, { method: "DELETE", credentials });
  if (!response.ok) throw unexpectedStatus(path, response);
}
