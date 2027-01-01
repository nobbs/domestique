import { describe, expect, it } from "vitest";
import type { Position } from "../../api/types";
import { cumulativeMetres, haversineMetres } from "../../lib/profile";
import { turnPath } from "./turns";

// East for about 365 m, then north for about 334 m.
const corner: Position[] = [
  [8, 49],
  [8.005, 49],
  [8.005, 49.003],
];
const [, turnAt = 0, total = 0] = cumulativeMetres(corner);

describe("a turn's path", () => {
  it("runs through the turn, cut inside segments far longer than it", () => {
    const path = turnPath(corner, turnAt);

    expect(path?.line).toHaveLength(3);
    expect(path?.line[1]).toEqual(corner[1]);
    expect(cumulativeMetres(path?.line ?? []).at(-1)).toBeCloseTo(120, 0);
    expect(path?.arriving).toBeCloseTo(90, 0);
    expect(path?.leaving).toBeCloseTo(0, 0);
  });

  it("stays on the line at either end", () => {
    const first = turnPath(corner, 0);
    expect(first?.line[0]).toEqual(corner[0]);
    expect(first?.arriving).toBeCloseTo(90, 0);

    const last = turnPath(corner, total)?.line.at(-1) as Position;
    expect(haversineMetres(last, corner[2] as Position)).toBeLessThan(0.1);
  });

  it("is none where there is no line", () => {
    expect(turnPath([], 0)).toBeNull();
    expect(
      turnPath(
        [
          [8, 49],
          [8, 49],
        ],
        0,
      ),
    ).toBeNull();
  });
});
