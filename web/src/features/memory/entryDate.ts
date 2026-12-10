/** A stored "YYYY-MM-DD HH:MM:SS" shown without a midnight time. */
export function showDate(date: string): string {
  return date.endsWith(" 00:00:00") ? date.slice(0, 10) : date;
}
