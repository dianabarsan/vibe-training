import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { refreshActivity, type Activity } from "../../api/data";
import { formatDistance, formatDuration } from "./format";
import { statusKey } from "./queryKeys";
import { SplitsTable } from "./SplitsTable";

type ActivityRowProps = {
  activity: Activity;
  /** Reloads an open run's splits after each successful sync. */
  lastSyncAt: string | null;
};

// Same rule as the server's store.IsRun: only runs have computed splits.
function isRun(activity: Activity): boolean {
  return activity.type.includes("running");
}

/**
 * One activity; a run expands to show its computed splits and can be
 * refreshed from Garmin. A failed refresh shows nothing (only the console).
 */
export function ActivityRow({ activity, lastSyncAt }: ActivityRowProps) {
  const [isOpen, setIsOpen] = useState(false);
  const queryClient = useQueryClient();
  const refresh = useMutation({
    mutationFn: () => refreshActivity(activity.id),
    // Show the refresh running without waiting for the next poll.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: statusKey }),
    onError: (error) => console.error(error),
  });
  const summary = [
    activity.day,
    activity.name,
    activity.distanceM > 0 ? formatDistance(activity.distanceM) : null,
    formatDuration(activity.durationS),
  ]
    .filter((part) => part !== null)
    .join(" · ");

  if (!isRun(activity)) return <li>{summary}</li>;

  return (
    <li>
      <button
        type="button"
        className="activity-button"
        aria-expanded={isOpen}
        onClick={() => setIsOpen(!isOpen)}
      >
        {summary}
      </button>
      <button
        type="button"
        aria-label={`Refresh the run of ${activity.day}`}
        disabled={refresh.isPending}
        onClick={() => refresh.mutate()}
      >
        Refresh
      </button>
      {isOpen && (
        <SplitsTable activityId={activity.id} lastSyncAt={lastSyncAt} />
      )}
    </li>
  );
}
