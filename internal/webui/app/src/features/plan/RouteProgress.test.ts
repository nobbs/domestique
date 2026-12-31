import { describe, expect, it } from "vitest";
import type { PlanRoutePreview } from "../../api/types";
import { changesFigures, changeText, routeChange } from "./RouteProgress";

const route = (coordinates: number[][], distanceMetres: number, ascentMetres: number) =>
  ({
    geometry: { type: "LineString", coordinates },
    distanceMetres,
    ascentMetres,
  }) as PlanRoutePreview;
const before = route([[8, 49]], 10_000, 200);

describe("what a new route changed", () => {
  it("is told in distance and climb, either way", () => {
    expect(changeText(routeChange(before, route([[9, 49]], 8_800, 240)))).toBe(
      "1.2 km shorter · 40 m more climb",
    );
    expect(changeText(routeChange(before, route([[9, 49]], 10_120, 190)))).toBe(
      "120 m longer · 10 m less climb",
    );
  });

  it("is nothing worth a figure when both barely moved", () => {
    const change = routeChange(before, route([[9, 49]], 10_049, 204));
    expect(changesFigures(change)).toBe(false);
    expect(changeText(change)).toBe("");
  });

  it("is said to be the same only when the line is", () => {
    expect(changeText(routeChange(before, route([[8, 49]], 10_000, 200)))).toBe("same as before");
  });

  it("is not compared when no route stood before", () => {
    expect(changeText(routeChange(null, before))).toBe("");
  });
});
