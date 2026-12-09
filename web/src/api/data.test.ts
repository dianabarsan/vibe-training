import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  getActivities,
  getSplits,
  getStatus,
  stopSync,
  sync,
  type Status,
} from "./data";
import { UnauthorizedError } from "./errors";

const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status });
}

const status: Status = {
  state: "throttled",
  retryAt: "2026-12-04T10:30:00Z",
  lastSyncAt: null,
  skippedItems: 2,
  unavailable: ["sleep"],
  counts: { running: 3 },
  health: { daily: 10 },
  splits: { done: 1, total: 3 },
  historyFrom: "2026-01-01",
};

test("getStatus returns the status JSON", async () => {
  fetchMock.mockResolvedValue(jsonResponse(status));

  await expect(getStatus()).resolves.toEqual(status);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/status", {
    credentials: "same-origin",
  });
});

test("getStatus rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(getStatus()).rejects.toThrow("unexpected status 500");
});

test.each([
  ["a non-object", "nope"],
  ["an unknown state", { ...status, state: "weird" }],
  ["a bad retryAt", { ...status, retryAt: 5 }],
  ["a bad counts map", { ...status, counts: { running: "x" } }],
  ["a bad unavailable list", { ...status, unavailable: [1] }],
  ["a missing splits object", { ...status, splits: null }],
])("getStatus rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getStatus()).rejects.toThrow("unexpected response");
});

test("getActivities returns the list", async () => {
  const list = [
    {
      id: 7,
      day: "2026-12-03",
      type: "running",
      name: "Morning",
      distanceM: 5000,
      durationS: 1500,
    },
  ];
  fetchMock.mockResolvedValue(jsonResponse(list));

  await expect(getActivities()).resolves.toEqual(list);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/activities", {
    credentials: "same-origin",
  });
});

test.each([
  ["a non-list", {}],
  ["a bad item", [{ id: "x" }]],
])("getActivities rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getActivities()).rejects.toThrow("unexpected response");
});

test("getSplits returns the splits of one activity", async () => {
  const splits = [
    { index: 1, distanceM: 1000, durationS: 300, avgHR: 150, partial: false },
  ];
  fetchMock.mockResolvedValue(jsonResponse(splits));

  await expect(getSplits(7)).resolves.toEqual(splits);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/activities/7/splits", {
    credentials: "same-origin",
  });
});

test("getSplits rejects a bad item", async () => {
  fetchMock.mockResolvedValue(jsonResponse([{ index: 1 }]));

  await expect(getSplits(7)).rejects.toThrow("unexpected response");
});

test("sync posts the trigger", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await sync("refresh");

  expect(fetchMock).toHaveBeenCalledWith("/api/data/sync", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ trigger: "refresh" }),
  });
});

test("sync rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(sync("timer")).rejects.toThrow("unexpected status 500");
});

test("stopSync posts the stop", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await stopSync();

  expect(fetchMock).toHaveBeenCalledWith("/api/data/sync/stop", {
    method: "POST",
    credentials: "same-origin",
  });
});

test("stopSync rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(stopSync()).rejects.toThrow("unexpected status 500");
});

test.each([
  ["getStatus", () => getStatus()],
  ["getActivities", () => getActivities()],
  ["getSplits", () => getSplits(7)],
  ["sync", () => sync("timer")],
  ["stopSync", () => stopSync()],
])("%s throws UnauthorizedError on 401", async (_name, call) => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(call()).rejects.toBeInstanceOf(UnauthorizedError);
});
