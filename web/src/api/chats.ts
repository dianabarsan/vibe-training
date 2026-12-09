// Calls to the Go server's chat routes. The server sends snake_case JSON;
// it is checked and turned into camelCase types here, so components can
// trust them. A 401 throws UnauthorizedError.

import {
  getBody,
  getJson,
  isRecord,
  postJson,
  unexpectedResponse,
  unexpectedStatus,
} from "./http";

export type ChatSummary = {
  id: number;
  title: string;
  /** RFC 3339 time of the first message. */
  startedAt: string;
  /** RFC 3339 time of the latest message. */
  lastMessageAt: string;
};

const roles = ["user", "assistant", "tool"] as const;

export type Role = (typeof roles)[number];

/** One saved message. Fields the server leaves out are empty strings. */
export type Row = {
  id: number;
  seq: number;
  turn: number;
  role: Role;
  createdAt: string;
  /** Text of a user or assistant row; tool results never reach the page. */
  content: string;
  toolName: string;
  /** The tool call's arguments as the model sent them (JSON text). */
  toolArgs: string;
  isError: boolean;
  /** The error's one-line message, when isError. */
  errorMessage: string;
  /** False when the row was saved without a finished sync. */
  dataFresh: boolean;
};

export type ChatDetail = ChatSummary & {
  rows: Row[];
  turnRunning: boolean;
};

/** The server refused a message (400 or 503) and said why. */
export class RefusedError extends Error {
  readonly reason: string;

  constructor(path: string, reason: string) {
    super(`${path}: refused: ${reason}`);
    this.name = "RefusedError";
    this.reason = reason;
  }
}

// The statuses whose {"error"} text is meant for the person sending.
const refusedStatuses = [400, 503];

function isOptionalString(value: unknown): value is string | undefined {
  return value === undefined || typeof value === "string";
}

function isRole(value: unknown): value is Role {
  return roles.some((role) => role === value);
}

function toChatSummary(value: unknown): ChatSummary | null {
  if (
    !isRecord(value) ||
    typeof value.id !== "number" ||
    typeof value.title !== "string" ||
    typeof value.started_at !== "string" ||
    typeof value.last_message_at !== "string"
  )
    return null;
  return {
    id: value.id,
    title: value.title,
    startedAt: value.started_at,
    lastMessageAt: value.last_message_at,
  };
}

function toRow(value: unknown): Row | null {
  if (
    !isRecord(value) ||
    typeof value.id !== "number" ||
    typeof value.seq !== "number" ||
    typeof value.turn !== "number" ||
    !isRole(value.role) ||
    typeof value.created_at !== "string" ||
    !isOptionalString(value.content) ||
    !isOptionalString(value.tool_name) ||
    !isOptionalString(value.tool_args) ||
    typeof value.is_error !== "boolean" ||
    !isOptionalString(value.error_message) ||
    typeof value.data_fresh !== "boolean"
  )
    return null;
  return {
    id: value.id,
    seq: value.seq,
    turn: value.turn,
    role: value.role,
    createdAt: value.created_at,
    content: value.content ?? "",
    toolName: value.tool_name ?? "",
    toolArgs: value.tool_args ?? "",
    isError: value.is_error,
    errorMessage: value.error_message ?? "",
    dataFresh: value.data_fresh,
  };
}

function toChatDetail(value: unknown): ChatDetail | null {
  const summary = toChatSummary(value);
  if (
    summary === null ||
    !isRecord(value) ||
    !Array.isArray(value.rows) ||
    typeof value.turn_running !== "boolean"
  )
    return null;
  const rows = value.rows.map(toRow);
  if (!rows.every((row) => row !== null)) return null;
  return {
    ...summary,
    rows,
    turnRunning: value.turn_running,
  };
}

/** GETs path and converts the body; a body convert refuses is an error. */
async function getConverted<T>(
  path: string,
  convert: (value: unknown) => T | null,
): Promise<T> {
  const result = convert(await getBody(path));
  if (result === null) throw unexpectedResponse(path);
  return result;
}

function parseJson(data: string): unknown {
  try {
    return JSON.parse(data);
  } catch {
    return null;
  }
}

/** Turns a refused send into RefusedError and any other failure into an error. */
async function sendFailure(path: string, response: Response): Promise<Error> {
  if (!refusedStatuses.includes(response.status))
    return unexpectedStatus(path, response);
  const body = parseJson(await response.text());
  if (isRecord(body) && typeof body.error === "string")
    return new RefusedError(path, body.error);
  return unexpectedStatus(path, response);
}

/** All chats, newest first. */
export function getChats(): Promise<ChatSummary[]> {
  return getConverted("/api/chats", (value) => {
    if (!Array.isArray(value)) return null;
    const chats = value.map(toChatSummary);
    return chats.every((found) => found !== null) ? chats : null;
  });
}

/** One chat with its saved rows and whether a turn is running. */
export function getChat(chatId: number): Promise<ChatDetail> {
  return getConverted(`/api/chats/${chatId}`, toChatDetail);
}

/** Whether the server has an LLM key, so messages can be sent. */
export async function isLlmConnected(): Promise<boolean> {
  const path = "/api/chats/status";
  const body = await getJson(
    path,
    (value): value is { llm_connected: boolean } =>
      isRecord(value) && typeof value.llm_connected === "boolean",
  );
  return body.llm_connected;
}

/** Creates a chat with text as its first message and starts the turn. */
export async function startChat(text: string): Promise<ChatSummary> {
  const path = "/api/chats";
  const response = await postJson(path, { text });
  if (!response.ok) throw await sendFailure(path, response);
  const started = toChatSummary(await response.json());
  if (started === null) throw unexpectedResponse(path);
  return started;
}

/** Adds a message to a chat; it joins the running turn if there is one. */
export async function sendMessage(chatId: number, text: string): Promise<void> {
  const path = `/api/chats/${chatId}/messages`;
  const response = await postJson(path, { text });
  if (!response.ok) throw await sendFailure(path, response);
}

/** The chat's event stream, sending the rows after afterSeq first. */
export function chatStreamUrl(chatId: number, afterSeq: number): string {
  return `/api/chats/${chatId}/stream?after=${afterSeq}`;
}

/** Reads a `row` event's data; null if it isn't a row. */
export function parseRow(data: string): Row | null {
  return toRow(parseJson(data));
}

/** Reads a `turn` event's data; null if it isn't one. */
export function parseTurn(data: string): boolean | null {
  const body = parseJson(data);
  if (!isRecord(body) || typeof body.running !== "boolean") return null;
  return body.running;
}
