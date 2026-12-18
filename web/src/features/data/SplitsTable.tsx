import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { getSplits } from "../../api/data";
import { formatDistance, formatDuration, formatPace, noValue } from "./format";
import { splitsKey } from "./queryKeys";

type SplitsTableProps = {
  activityId: number;
  lastSyncAt: string | null;
};

/** The computed splits of one run; fetched when it first shows. */
export function SplitsTable({ activityId, lastSyncAt }: SplitsTableProps) {
  const splits = useQuery({
    queryKey: splitsKey(activityId, lastSyncAt),
    queryFn: () => getSplits(activityId),
    // Keeps the table on screen while the reload runs.
    placeholderData: keepPreviousData,
  });

  if (splits.isError) {
    return <p role="alert">Couldn't load the splits. Try again later.</p>;
  }
  if (splits.isPending) return <p>Loading splits…</p>;
  if (splits.data.length === 0) return <p>No splits yet</p>;

  return (
    <div className="scroll-x">
      <table>
        <caption>Computed splits</caption>
        <thead>
          <tr>
            <th scope="col">Km</th>
            <th scope="col">Distance</th>
            <th scope="col">Time</th>
            <th scope="col">Pace</th>
            <th scope="col">Avg HR</th>
          </tr>
        </thead>
        <tbody>
          {splits.data.map((split) => (
            <tr key={split.index}>
              <td>
                {split.partial ? `${split.index} (partial)` : split.index}
              </td>
              <td>{formatDistance(split.distanceM)}</td>
              <td>{formatDuration(split.durationS)}</td>
              <td>{formatPace(split.distanceM, split.durationS)}</td>
              {/* The server sends 0 when the watch recorded no heart rate. */}
              <td>{split.avgHR > 0 ? Math.round(split.avgHR) : noValue}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
