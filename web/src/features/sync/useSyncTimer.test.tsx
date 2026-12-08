import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { sync, type SyncTrigger } from "../../api/data";
import { statusKey } from "../data/queryKeys";
import { syncIntervalMs, useSyncTimer } from "./useSyncTimer";

vi.mock("../../api/data");

const minute = 60_000;

beforeEach(() => {
  vi.useFakeTimers();
  vi.mocked(sync).mockResolvedValue();
});

afterEach(() => {
  vi.resetAllMocks();
  vi.useRealTimers();
});

function renderTimer() {
  const client = new QueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return { ...renderHook(() => useSyncTimer(), { wrapper }), client };
}

async function start(
  run: (trigger: SyncTrigger) => Promise<void>,
  trigger: SyncTrigger,
) {
  await act(async () => {
    await run(trigger);
  });
}

test("the interval is 15 minutes", () => {
  expect(syncIntervalMs).toBe(15 * minute);
});

test("starting a sync posts the trigger", async () => {
  const { result } = renderTimer();

  await start(result.current, "app_open");

  expect(sync).toHaveBeenCalledExactlyOnceWith("app_open");
});

test("a started sync reloads the status", async () => {
  const { result, client } = renderTimer();
  const invalidate = vi.spyOn(client, "invalidateQueries");

  await start(result.current, "refresh");

  expect(invalidate).toHaveBeenCalledWith({ queryKey: statusKey });
});

test("a failed sync rejects for the caller and the timer keeps going", async () => {
  vi.mocked(sync).mockRejectedValueOnce(new Error("boom"));
  const { result } = renderTimer();

  await act(async () => {
    await expect(result.current("refresh")).rejects.toThrow("boom");
  });
  await act(() => vi.advanceTimersByTimeAsync(15 * minute));

  expect(sync).toHaveBeenLastCalledWith("timer");
});

test("syncs every 15 minutes after the last page sync", async () => {
  const { result } = renderTimer();
  await start(result.current, "app_open");

  await act(() => vi.advanceTimersByTimeAsync(14 * minute));
  expect(sync).toHaveBeenCalledTimes(1);

  await act(() => vi.advanceTimersByTimeAsync(minute));
  expect(sync).toHaveBeenCalledTimes(2);
  expect(sync).toHaveBeenLastCalledWith("timer");

  await act(() => vi.advanceTimersByTimeAsync(15 * minute));
  expect(sync).toHaveBeenCalledTimes(3);
  expect(sync).toHaveBeenLastCalledWith("timer");
});

test("refresh restarts the timer", async () => {
  const { result } = renderTimer();
  await start(result.current, "app_open");

  await act(() => vi.advanceTimersByTimeAsync(10 * minute));
  await start(result.current, "refresh");
  expect(sync).toHaveBeenLastCalledWith("refresh");

  await act(() => vi.advanceTimersByTimeAsync(5 * minute));
  expect(sync).toHaveBeenCalledTimes(2);

  await act(() => vi.advanceTimersByTimeAsync(10 * minute));
  expect(sync).toHaveBeenCalledTimes(3);
  expect(sync).toHaveBeenLastCalledWith("timer");
});

test("the timer stops when the page unmounts", async () => {
  const { result, unmount } = renderTimer();
  await start(result.current, "app_open");

  unmount();
  await act(() => vi.advanceTimersByTimeAsync(30 * minute));

  expect(sync).toHaveBeenCalledTimes(1);
});
