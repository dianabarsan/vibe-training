import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import {
  FetchHistoryError,
  fetchHistory,
  type SyncTrigger,
} from "../../api/data";
import { ActivityList } from "./ActivityList";
import { statusKey } from "./queryKeys";
import { useStatus } from "./useStatus";

type DataPageProps = {
  onBack: () => void;
  onSync: (trigger: SyncTrigger) => Promise<void>;
};

type HistoryRequest = { from: string; resume: boolean };

/** Refresh, fetch history and the latest activities. */
export function DataPage({ onBack, onSync }: DataPageProps) {
  const queryClient = useQueryClient();
  const status = useStatus();
  const refresh = useMutation({ mutationFn: () => onSync("refresh") });
  const [from, setFrom] = useState("");
  const history = useMutation({
    mutationFn: ({ from, resume }: HistoryRequest) =>
      fetchHistory(from, resume),
    // Show the running state without waiting for the next poll.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: statusKey }),
  });
  const isSyncing = status.data?.state === "syncing";
  const isWorking = isSyncing || status.data?.state === "throttled";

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
          {isSyncing && <p role="status">Syncing…</p>}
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
          <div className="actions">
            <label>
              Fetch history from{" "}
              <input
                type="date"
                value={from}
                onChange={(event) => setFrom(event.target.value)}
              />
            </label>
            <button
              type="button"
              disabled={from === "" || isSyncing || history.isPending}
              onClick={() => history.mutate({ from, resume: false })}
            >
              Fetch history
            </button>
            <button
              type="button"
              disabled={isSyncing || history.isPending}
              onClick={() => history.mutate({ from: "", resume: true })}
            >
              Resume fetch history
            </button>
          </div>
          {history.isError && (
            <p role="alert">
              {history.error instanceof FetchHistoryError
                ? history.error.message
                : "Couldn't start the fetch history. Try again."}
            </p>
          )}
          <h2>Latest activities</h2>
          <ActivityList lastSyncAt={status.data.lastSyncAt} />
        </>
      )}
    </main>
  );
}
