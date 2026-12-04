import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
} from "@tanstack/react-query";
import { fetchYear, getStatus, refresh } from "../../api/data";
import { ActivityList } from "./ActivityList";
import { statusKey } from "./queryKeys";
import { StatusPanel } from "./StatusPanel";

type DataPageProps = {
  onBack: () => void;
};

const pollMs = 5000;

type ActionProps = {
  label: string;
  errorText: string;
  mutation: UseMutationResult<void, Error, void>;
  isBlocked: boolean;
};

function Action({ label, errorText, mutation, isBlocked }: ActionProps) {
  return (
    <>
      <button
        type="button"
        disabled={isBlocked || mutation.isPending}
        onClick={() => mutation.mutate()}
      >
        {label}
      </button>
      {mutation.isError && <p role="alert">{errorText}</p>}
    </>
  );
}

/** Garmin sync status, what is stored, and the latest activities. */
export function DataPage({ onBack }: DataPageProps) {
  const queryClient = useQueryClient();
  // Polling stops with the page: the query has no observer left to refetch.
  const status = useQuery({
    queryKey: statusKey,
    queryFn: getStatus,
    refetchInterval: pollMs,
  });
  const onSuccess = () =>
    queryClient.invalidateQueries({ queryKey: statusKey });
  const refreshMutation = useMutation({
    mutationFn: () => refresh(),
    onSuccess,
  });
  const fetchYearMutation = useMutation({
    mutationFn: () => fetchYear(),
    onSuccess,
  });

  const isWorking =
    status.data?.state === "syncing" || status.data?.state === "throttled";
  const isAnyPending = refreshMutation.isPending || fetchYearMutation.isPending;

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
            <Action
              label="Refresh"
              errorText="Couldn't start the refresh. Try again."
              mutation={refreshMutation}
              isBlocked={isWorking || isAnyPending}
            />
            <Action
              label="Fetch another year"
              errorText="Couldn't fetch another year. Try again."
              mutation={fetchYearMutation}
              isBlocked={isWorking || isAnyPending}
            />
          </div>
          <h2>Latest activities</h2>
          <ActivityList lastSyncAt={status.data.lastSyncAt} />
        </>
      )}
    </main>
  );
}
