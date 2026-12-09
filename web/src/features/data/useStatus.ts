import { useQuery } from "@tanstack/react-query";
import { getStatus } from "../../api/data";
import { statusKey } from "./queryKeys";

// Faster while a sync runs so progress looks live.
const pollSyncingMs = 2000;
const pollIdleMs = 5000;

/**
 * The Garmin sync status, polled while a page using it is open. The Data and
 * Chat pages share it. Polling stops with the page: the query has no observer
 * left to refetch.
 */
export function useStatus() {
  return useQuery({
    queryKey: statusKey,
    queryFn: getStatus,
    refetchInterval: (query) =>
      query.state.data?.state === "syncing" ? pollSyncingMs : pollIdleMs,
  });
}
