// Query keys of the Data page, shared so a mutation can invalidate a query.

export const statusKey = ["data", "status"] as const;

/** Keyed by the last successful sync's time, so each one reloads the list. */
export const activitiesKey = (lastSyncAt: string | null) =>
  ["data", "activities", lastSyncAt] as const;

/** Keyed like the list, so a successful sync reloads an open run's splits. */
export const splitsKey = (activityId: number, lastSyncAt: string | null) =>
  ["data", "splits", activityId, lastSyncAt] as const;
