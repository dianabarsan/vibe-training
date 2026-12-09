import type { Status } from "../../api/data";

const metresPerKm = 1000;
const secondsPerMinute = 60;
const secondsPerHour = 3600;
const msPerMinute = 60_000;
const minutesPerHour = 60;
const hoursPerDay = 24;
export const noValue = "–";

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** Distance in km with 2 decimals. */
export function formatDistance(metres: number): string {
  return `${(metres / metresPerKm).toFixed(2)} km`;
}

/** m:ss, or h:mm:ss from one hour on. */
export function formatDuration(seconds: number): string {
  const total = Math.round(seconds);
  const hours = Math.floor(total / secondsPerHour);
  const minutes = Math.floor((total % secondsPerHour) / secondsPerMinute);
  const rest = pad2(total % secondsPerMinute);
  if (hours > 0) return `${hours}:${pad2(minutes)}:${rest}`;
  return `${minutes}:${rest}`;
}

/** Pace as min:ss per km; a dash when there is no distance. */
export function formatPace(distanceM: number, durationS: number): string {
  if (distanceM <= 0) return noValue;
  const perKm = Math.round(durationS / (distanceM / metresPerKm));
  const minutes = Math.floor(perKm / secondsPerMinute);
  return `${minutes}:${pad2(perKm % secondsPerMinute)} /km`;
}

/** How long before nowMs an RFC 3339 time was, in the largest fitting unit. */
export function formatAge(iso: string, nowMs: number): string {
  const minutes = Math.floor((nowMs - Date.parse(iso)) / msPerMinute);
  if (minutes < 1) return "just now";
  if (minutes < minutesPerHour) return `${minutes} min ago`;
  const hours = Math.floor(minutes / minutesPerHour);
  if (hours < hoursPerDay) return `${hours} h ago`;
  return `${Math.floor(hours / hoursPerDay)} d ago`;
}

/** The local time of day, HH:MM. */
export function formatClock(iso: string): string {
  const time = new Date(iso);
  return `${pad2(time.getHours())}:${pad2(time.getMinutes())}`;
}

/** The headline for the sync state. */
export function statusText(status: Pick<Status, "state" | "retryAt">): string {
  switch (status.state) {
    case "not_connected":
      return "Garmin: not connected (add GARMIN_API_KEY)";
    case "key_rejected":
      return "Garmin rejected the key";
    case "syncing":
      return "Syncing…";
    case "throttled":
      return status.retryAt === null
        ? "Throttled by Garmin"
        : `Throttled by Garmin, retrying at ${formatClock(status.retryAt)}`;
    case "up_to_date":
      return "Up to date";
    case "idle":
      return "Waiting for the next sync";
  }
}
