import type { Status } from "../../api/data";
import { formatAge, statusText } from "./format";

type StatusPanelProps = {
  status: Status;
  /** The time the status was fetched, so "ago" doesn't depend on the clock. */
  fetchedAtMs: number;
};

const healthLabels: Record<string, string> = {
  daily: "Daily summaries",
  sleep: "Sleep",
  hrv: "HRV",
  vo2max: "VO2 max",
};

function typeLabel(key: string): string {
  return key.replaceAll("_", " ");
}

/** What the sync is doing and what is stored so far. */
export function StatusPanel({ status, fetchedAtMs }: StatusPanelProps) {
  const counts = Object.entries(status.counts);
  const health = Object.entries(status.health);

  return (
    <section aria-label="Sync status">
      <p role="status">{statusText(status)}</p>
      {/* Outside the live region: it changes every minute and would be
          announced each time. */}
      {status.lastSyncAt !== null && (
        <p>Last sync {formatAge(status.lastSyncAt, fetchedAtMs)}</p>
      )}
      {status.skippedItems > 0 && (
        <p>
          {status.skippedItems} {status.skippedItems === 1 ? "item" : "items"}{" "}
          couldn't be fetched
        </p>
      )}
      {status.unavailable.length > 0 && (
        <p>Not available from Garmin: {status.unavailable.join(", ")}</p>
      )}
      {status.splits.total > 0 && (
        <p>
          <progress
            aria-label="Runs split"
            value={status.splits.done}
            max={status.splits.total}
          />{" "}
          {status.splits.done} / {status.splits.total} runs split
        </p>
      )}
      {counts.length > 0 && (
        <ul aria-label="Activities stored">
          {counts.map(([key, n]) => (
            <li key={key}>
              {typeLabel(key)}: {n}
            </li>
          ))}
        </ul>
      )}
      {health.length > 0 && (
        <ul aria-label="Health days stored">
          {health.map(([key, n]) => (
            <li key={key}>
              {healthLabels[key] ?? key}: {n}
            </li>
          ))}
        </ul>
      )}
      {status.historyFrom !== "" && <p>History from: {status.historyFrom}</p>}
    </section>
  );
}
