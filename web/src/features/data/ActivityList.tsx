import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { getActivities } from "../../api/data";
import { ActivityRow } from "./ActivityRow";
import { activitiesKey } from "./queryKeys";

type ActivityListProps = {
  lastSyncAt: string | null;
  /** Activities stored so far, over all types. */
  stored: number;
  /** Runs split so far; an open run reloads its splits when it grows. */
  splitsDone: number;
};

/** The latest activities, reloaded after each finished sync. */
export function ActivityList({
  lastSyncAt,
  stored,
  splitsDone,
}: ActivityListProps) {
  const activities = useQuery({
    queryKey: activitiesKey(lastSyncAt, stored),
    queryFn: getActivities,
    // Keeps the list on screen while the reload runs.
    placeholderData: keepPreviousData,
  });

  if (activities.isError) {
    return <p role="alert">Couldn't load the activities. Try again later.</p>;
  }
  if (activities.isPending) return <p>Loading activities…</p>;
  if (activities.data.length === 0) return <p>No activities yet</p>;

  return (
    <ul className="activity-list">
      {activities.data.map((activity) => (
        <ActivityRow
          key={activity.id}
          activity={activity}
          splitsDone={splitsDone}
        />
      ))}
    </ul>
  );
}
