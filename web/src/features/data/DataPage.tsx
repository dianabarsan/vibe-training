import { useMutation } from "@tanstack/react-query";
import type { SyncTrigger } from "../../api/data";
import { ActivityList } from "./ActivityList";
import { StatusPanel } from "./StatusPanel";
import { useStatus } from "./useStatus";

type DataPageProps = {
  onBack: () => void;
  onSync: (trigger: SyncTrigger) => Promise<void>;
};

/** Garmin sync status, what is stored, and the latest activities. */
export function DataPage({ onBack, onSync }: DataPageProps) {
  const status = useStatus();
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
