import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { sync, type SyncTrigger } from "../../api/data";
import { statusKey } from "../data/queryKeys";

export const syncIntervalMs = 15 * 60_000;

/**
 * Returns a function that starts a sync and restarts the 15-minute timer, so
 * the next timer sync comes 15 minutes after the last one this page started.
 * The returned promise rejects if the request fails. The timer stops when the
 * component using it unmounts.
 */
export function useSyncTimer(): (trigger: SyncTrigger) => Promise<void> {
  const queryClient = useQueryClient();
  const { mutateAsync } = useMutation({
    mutationFn: (trigger: SyncTrigger) => sync(trigger),
    // Show the new state on the Data page without waiting for the next poll.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: statusKey }),
  });
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => () => clearTimeout(timer.current), []);

  function start(trigger: SyncTrigger): Promise<void> {
    clearTimeout(timer.current);
    // Timer syncs stay silent on failure; a 401 is handled by the query client.
    timer.current = setTimeout(() => {
      start("timer").catch(() => {});
    }, syncIntervalMs);
    return mutateAsync(trigger);
  }
  return start;
}
