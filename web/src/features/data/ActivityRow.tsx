import { useState } from "react";
import type { Activity } from "../../api/data";
import { formatDistance, formatDuration } from "./format";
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

/** One activity; a run expands to show its computed splits. */
export function ActivityRow({ activity, lastSyncAt }: ActivityRowProps) {
  const [isOpen, setIsOpen] = useState(false);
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
      {isOpen && (
        <SplitsTable activityId={activity.id} lastSyncAt={lastSyncAt} />
      )}
    </li>
  );
}
