import { describe, expect, it } from "vitest";
import { alertTaskLabel, alertText } from "./alertText";

/** What `cmd/domestique/tasks.go` declares. */
const DECLARED: Record<string, string[]> = {
  "sync:source": ["succeeded", "recovered", "state", "source", "empty_source", "stale"],
  "sync:target": [
    "succeeded",
    "recovered",
    "state",
    "authorization",
    "destination",
    "course",
    "deletion_limit",
  ],
  "sync:clear": ["succeeded", "recovered", "state", "authorization", "destination"],
  "sync:plan": [
    "succeeded",
    "recovered",
    "state",
    "source",
    "authorization",
    "destination",
    "course",
    "deletion_limit",
  ],
  "activity:analyse": ["recovered", "token", "allowance", "executable", "unusable", "state"],
  "surface:index": ["build"],
};

describe("alertText", () => {
  it.each(Object.entries(DECLARED))("explains every alert %s declares", (task, alerts) => {
    for (const alert of alerts) {
      expect(alertText(task, alert).description, `${task} ${alert}`).toBeTruthy();
    }
    const labels = alerts.map((alert) => alertText(task, alert).label);
    expect(new Set(labels).size).toBe(alerts.length);
    expect(alertTaskLabel(task, "Read from Komoot")).not.toBe(task);
  });

  it("names the library read the way the sync page does", () => {
    expect(alertTaskLabel("sync:source", "Read from Komoot")).toBe("Read from Komoot");
  });

  it("falls back to the service's own words for what it does not know", () => {
    expect(alertText("sync:source", "new_reason")).toEqual({ label: "new reason" });
    expect(alertText("new:task", "state")).toEqual({ label: "state" });
    expect(alertTaskLabel("new:task", "")).toBe("new:task");
  });
});
