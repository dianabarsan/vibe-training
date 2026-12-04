// Query keys of the Data page, shared so a mutation can invalidate a query.

export const statusKey = ["data", "status"] as const;

/** Keyed by the last sync time, so a finished sync reloads the list. */
export const activitiesKey = (lastSyncAt: string | null) =>
  ["data", "activities", lastSyncAt] as const;

export const splitsKey = (activityId: number) =>
  ["data", "splits", activityId] as const;
