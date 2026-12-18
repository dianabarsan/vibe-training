const metresPerKm = 1000;
const secondsPerMinute = 60;
const secondsPerHour = 3600;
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

/** The local time of day, HH:MM. */
export function formatClock(iso: string): string {
  const time = new Date(iso);
  return `${pad2(time.getHours())}:${pad2(time.getMinutes())}`;
}
