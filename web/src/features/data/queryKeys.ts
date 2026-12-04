// Query keys of the Data page, shared so a mutation can invalidate a query.

export const statusKey = ["data", "status"] as const;

/**
 * Keyed by the last sync time and the stored count, so a finished sync and a
 * backfill that stores more both reload the list.
 */
export const activitiesKey = (lastSyncAt: string | null, stored: number) =>
  ["data", "activities", lastSyncAt, stored] as const;

/** Keyed by the number of runs split so far, so new splits reload it. */
export const splitsKey = (activityId: number, splitsDone: number) =>
  ["data", "splits", activityId, splitsDone] as const;
