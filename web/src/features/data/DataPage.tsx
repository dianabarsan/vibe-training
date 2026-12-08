import { useMutation, useQuery } from "@tanstack/react-query";
import { getStatus, type SyncTrigger } from "../../api/data";
import { ActivityList } from "./ActivityList";
import { statusKey } from "./queryKeys";
import { StatusPanel } from "./StatusPanel";

type DataPageProps = {
  onBack: () => void;
  onSync: (trigger: SyncTrigger) => Promise<void>;
};

// Faster while a sync runs so progress looks live.
const pollSyncingMs = 2000;
const pollIdleMs = 5000;

/** Garmin sync status, what is stored, and the latest activities. */
export function DataPage({ onBack, onSync }: DataPageProps) {
  // Polling stops with the page: the query has no observer left to refetch.
  const status = useQuery({
    queryKey: statusKey,
    queryFn: getStatus,
    refetchInterval: (query) =>
      query.state.data?.state === "syncing" ? pollSyncingMs : pollIdleMs,
  });
  const refresh = useMutation({ mutationFn: () => onSync("refresh") });
  const isWorking =
    status.data?.state === "syncing" || status.data?.state === "throttled";

  return (
    <main>
      <header className="page-header">
        <h1>Garmin data</h1>
        <button type="button" onClick={onBack}>
          Back
        </button>
      </header>
      {status.isError && (
        <p role="alert">Couldn't load the Garmin status. Try again later.</p>
      )}
      {status.isPending && <p>Loading…</p>}
      {status.data && (
        <>
          <StatusPanel
            status={status.data}
            fetchedAtMs={status.dataUpdatedAt}
          />
          <div className="actions">
            <button
              type="button"
              disabled={isWorking || refresh.isPending}
              onClick={() => refresh.mutate()}
            >
              Refresh
            </button>
          </div>
          {refresh.isError && (
            <p role="alert">Couldn't start the refresh. Try again.</p>
          )}
          <h2>Latest activities</h2>
          <ActivityList
            lastSyncAt={status.data.lastSyncAt}
            stored={Object.values(status.data.counts).reduce(
              (sum, n) => sum + n,
              0,
            )}
            splitsDone={status.data.splits.done}
          />
        </>
      )}
    </main>
  );
}
