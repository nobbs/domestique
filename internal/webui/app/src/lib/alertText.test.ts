import { describe, expect, it } from "vitest";
import names from "./alertNames.json";
import { alertTaskLabel, alertText } from "./alertText";
import { phaseLabels } from "./syncLabels";

describe("alertText", () => {
  it.each(Object.entries(names.alerts))("explains every alert %s declares", (task, named) => {
    const alerts = Object.keys(named);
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

  it("shares the sync page's names with the service, which sends them to a phone", () => {
    for (const [provider, name] of Object.entries(names.reads)) {
      expect(phaseLabels([provider]).source).toBe(name);
    }
    expect(phaseLabels([])).toEqual({
      source: names.tasks["sync:source"],
      targets: names.tasks["sync:target"],
    });
  });

  it("falls back to the service's own words for what it does not know", () => {
    expect(alertText("sync:source", "new_reason")).toEqual({ label: "new reason" });
    expect(alertText("new:task", "state")).toEqual({ label: "state" });
    expect(alertTaskLabel("new:task", "")).toBe("new:task");
  });
});
