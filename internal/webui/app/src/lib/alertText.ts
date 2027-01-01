/**
 * What each alert an operator can switch is called, and what sends it.
 *
 * The service declares an alert as a task and a stable reason, and the same
 * reason means something different in each task. Every string is a constant: a
 * pair this build does not know falls back to the service's own words.
 */

export interface AlertText {
  label: string;
  /** What sends it. Absent for an alert this build does not know. */
  description?: string;
}

const DATABASE: AlertText = {
  label: "Database problem",
  description: "The service could not read or save its own data. The next run tries again.",
};

const WAHOO: Record<string, AlertText> = {
  state: DATABASE,
  authorization: {
    label: "Wahoo must be reconnected",
    description:
      "Wahoo no longer accepts a rider's connection. Nothing more is written to that account until the rider reconnects it.",
  },
  destination: {
    label: "Wahoo could not complete the write",
    description:
      "Wahoo could not be reached or refused a change. Some routes may already be written; the next run does the rest.",
  },
  course: {
    label: "Route could not be converted",
    description:
      "A route could not be turned into a course file for the bike computer, so the run stopped there for that account.",
  },
  deletion_limit: {
    label: "Held back by the deletion limit",
    description:
      "More than five routes would have been deleted from one account at once. Nothing was changed on it.",
  },
};

const TASK_ALERTS: Record<string, Record<string, AlertText>> = {
  "sync:source": {
    succeeded: {
      label: "Library read",
      description:
        "A read went through as usual, even when no route changed. Reads run hourly, but this is sent at most once every 6 hours.",
    },
    recovered: {
      label: "Library read again after a problem",
      description:
        "The first read that goes through after one that failed, was held back or could not start.",
    },
    state: DATABASE,
    source: {
      label: "Library could not be read",
      description:
        "A library could not be reached or its answer was incomplete. Its routes stay as they were last read.",
    },
    empty_source: {
      label: "Library came back empty",
      description:
        "A library that held routes suddenly lists none. Nothing is deleted unless Sync allows an empty library to delete routes.",
    },
    stale: {
      label: "No successful read for too long",
      description:
        "The last successful read is older than the time set in Sync under “Call the library stale after”.",
    },
  },
  "sync:target": {
    ...WAHOO,
    succeeded: {
      label: "Wahoo up to date",
      description:
        "A run went through as usual for a rider's account, even when nothing had to change. Sent at most once every 6 hours per account.",
    },
    recovered: {
      label: "Wahoo up to date again after a problem",
      description:
        "The first run that goes through after one that failed, was held back or could not start.",
    },
  },
  "sync:clear": {
    state: {
      label: "Database problem",
      description:
        "The service could not read or save its own data, so the deletion may be incomplete. Start it again to finish.",
    },
    authorization: {
      label: "Wahoo must be reconnected",
      description:
        "Wahoo no longer accepts the rider's connection, so the deletion stopped. It can be started again once reconnected.",
    },
    succeeded: {
      label: "Routes deleted",
      description: "All Domestique routes were deleted from a rider's account, as asked.",
    },
    recovered: {
      label: "Routes deleted after a problem",
      description: "The deletion went through after an earlier try failed or could not start.",
    },
    destination: {
      label: "Wahoo could not complete the deletion",
      description:
        "Wahoo could not be reached or refused a deletion. Some routes may still be there; start it again to finish.",
    },
  },
  "sync:plan": {
    ...WAHOO,
    succeeded: {
      label: "Plan update done",
      description:
        "A plan you published, changed or unpublished was passed on to every connected account. Also sent when there was none, such as when Wahoo must be reconnected.",
    },
    recovered: {
      label: "Plan update done on a later try",
      description:
        "A plan update went through after a try that failed, or when the regular check every 15 minutes found an update still to pass on.",
    },
    source: {
      label: "Plans could not be read",
      description: "The published plans could not be read from the service's own data.",
    },
  },
  "activity:analyse": {
    recovered: {
      label: "Ride analysed",
      description:
        "A ride was analysed after a check that failed or had no ride waiting. Sent at most once every 6 hours per rider, so not for every ride.",
    },
    token: {
      label: "Claude API key not accepted",
      description:
        "Create a new key in the Claude Console and put it on the server. Rides wait until then.",
    },
    allowance: {
      label: "Claude API limit reached",
      description:
        "Check the credit and the spend limit in the Claude Console. Waiting rides are tried again later.",
    },
    executable: {
      label: "Claude API not available",
      description:
        "The Claude API could not be reached or failed. Nothing to do: the ride is tried again later.",
    },
    unusable: {
      label: "Claude's answer was unusable",
      description:
        "The answer was empty, too long or not in the expected form. The ride is tried again later.",
    },
    state: {
      label: "Database problem",
      description: "The service could not read or save the ride data an analysis needs.",
    },
  },
  "surface:index": {
    build: {
      label: "Surface index could not be rebuilt",
      description:
        "The map data could not be downloaded or processed. The previous index stays in use until a rebuild works.",
    },
  },
};

const TASK_LABELS: Record<string, string> = {
  "sync:target": "Write to Wahoo",
  "sync:clear": "Delete all routes from Wahoo",
  "sync:plan": "Send plans to Wahoo",
  "activity:analyse": "Ride analysis",
  "surface:index": "Surface index",
};

/** The heading a task's alerts sit under. `readLabel` is the sync page's name for the library read. */
export function alertTaskLabel(task: string, readLabel: string): string {
  return task === "sync:source" ? readLabel : (TASK_LABELS[task] ?? task);
}

export function alertText(task: string, alert: string): AlertText {
  return TASK_ALERTS[task]?.[alert] ?? { label: alert.replaceAll("_", " ") };
}
