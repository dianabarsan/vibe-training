import { useMutation, useQueryClient } from "@tanstack/react-query";
import { stopSync, type Status } from "../../api/data";
import { statusKey } from "../data/queryKeys";
import { formatClock } from "../data/format";
import { texts } from "./texts";

type SyncLineProps = {
  status: Pick<Status, "state" | "retryAt">;
};

/** What the running sync is doing, and a button to stop it (decision 23). */
export function SyncLine({ status }: SyncLineProps) {
  const queryClient = useQueryClient();
  const stop = useMutation({
    mutationFn: stopSync,
    // Show the stopped state without waiting for the next poll.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: statusKey }),
  });
  const line =
    status.state === "throttled" && status.retryAt !== null
      ? texts.throttled(formatClock(status.retryAt))
      : texts.syncing;

  return (
    <div className="sync-line">
      <p role="status">{line}</p>
      <button
        type="button"
        disabled={stop.isPending}
        onClick={() => stop.mutate()}
      >
        {texts.stopSync}
      </button>
      {stop.isError && <p role="alert">{texts.stopFailed}</p>}
    </div>
  );
}
