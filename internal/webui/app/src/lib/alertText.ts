/**
 * What each alert an operator can switch is called, and what sends it.
 *
 * The service declares an alert as a task and a stable reason, and the same
 * reason means something different in each task. Every string is a constant: a
 * pair this build does not know falls back to the service's own words.
 *
 * The names live in `alertNames.json`, which the service reads too: a phone
 * notification carries the same ones. Only the descriptions are this page's own.
 */

import names from "./alertNames.json";

export interface AlertText {
  label: string;
  /** What sends it. Absent for an alert this build does not know. */
  description?: string;
}

const DATABASE = "The service could not read or save its own data. The next run tries again.";

const WAHOO = {
  state: DATABASE,
  authorization:
    "Wahoo no longer accepts a rider's connection. Nothing more is written to that account until the rider reconnects it.",
  destination:
    "Wahoo could not be reached or refused a change. Some routes may already be written; the next run does the rest.",
  course:
    "A route could not be turned into a course file for the bike computer, so the run stopped there for that account.",
  deletion_limit:
    "More than five routes would have been deleted from one account at once. Nothing was changed on it.",
};

/** One description for each name, so an alert named without one does not compile. */
type Descriptions = {
  [Task in keyof typeof names.alerts]: Record<keyof (typeof names.alerts)[Task], string>;
};

const DESCRIPTIONS: Descriptions = {
  "sync:source": {
    succeeded:
      "A read went through as usual, even when no route changed. Reads run hourly, but this is sent at most once every 6 hours.",
    recovered:
      "The first read that goes through after one that failed, was held back or could not start.",
    state: DATABASE,
    source:
      "A library could not be reached or its answer was incomplete. Its routes stay as they were last read.",
    empty_source:
      "A library that held routes suddenly lists none. Nothing is deleted unless Sync allows an empty library to delete routes.",
    stale:
      "The last successful read is older than the time set in Sync under “Call the library stale after”.",
  },
  "sync:target": {
    ...WAHOO,
    succeeded:
      "A run went through as usual for a rider's account, even when nothing had to change. Sent at most once every 6 hours per account.",
    recovered:
      "The first run that goes through after one that failed, was held back or could not start.",
  },
  "sync:clear": {
    state:
      "The service could not read or save its own data, so the deletion may be incomplete. Start it again to finish.",
    authorization:
      "Wahoo no longer accepts the rider's connection, so the deletion stopped. It can be started again once reconnected.",
    succeeded: "All Domestique routes were deleted from a rider's account, as asked.",
    recovered: "The deletion went through after an earlier try failed or could not start.",
    destination:
      "Wahoo could not be reached or refused a deletion. Some routes may still be there; start it again to finish.",
  },
  "sync:plan": {
    ...WAHOO,
    succeeded:
      "A plan you published, changed or unpublished was passed on to every connected account. Also sent when there was none, such as when Wahoo must be reconnected.",
    recovered:
      "A plan update went through after a try that failed, or when the regular check every 15 minutes found an update still to pass on.",
    source: "The published plans could not be read from the service's own data.",
  },
  "activity:analyse": {
    recovered:
      "A ride was analysed after a check that failed or had no ride waiting. Sent at most once every 6 hours per rider, so not for every ride.",
    token:
      "Create a new key in the Claude Console and put it on the server. Rides wait until then.",
    allowance:
      "Check the credit and the spend limit in the Claude Console. Waiting rides are tried again later.",
    executable:
      "The Claude API could not be reached, failed or refused the request. The ride is tried again later. If this repeats, check the service's log.",
    unusable:
      "Claude took longer than 3 minutes, or its answer was empty, too long or not in the expected form. A ride is skipped after 3 such tries. To try it again, press Analyse on its page.",
    state: "The service could not read or save the ride data an analysis needs.",
  },
  "surface:index": {
    build:
      "The map data could not be downloaded or processed. The previous index stays in use until a rebuild works.",
  },
};

const TASK_NAMES: Record<string, string> = names.tasks;
const ALERT_NAMES: Record<string, Record<string, string>> = names.alerts;
const ALERT_DESCRIPTIONS: Record<string, Record<string, string>> = DESCRIPTIONS;

/** The heading a task's alerts sit under. `readLabel` is the sync page's name for the library read. */
export function alertTaskLabel(task: string, readLabel: string): string {
  return task === "sync:source" ? readLabel : (TASK_NAMES[task] ?? task);
}

export function alertText(task: string, alert: string): AlertText {
  const label = ALERT_NAMES[task]?.[alert];
  const description = ALERT_DESCRIPTIONS[task]?.[alert];
  if (label === undefined || description === undefined) {
    return { label: alert.replaceAll("_", " ") };
  }

  return { label, description };
}
