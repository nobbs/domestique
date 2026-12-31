import { describe, expect, it } from "vitest";
import type { Position, WeatherPoint } from "../../api/types";
import { cumulativeMetres } from "../../lib/profile";
import { DIRECTION_MARGIN_KMH, loopDirection } from "./loopDirection";

const METRES_PER_DEGREE = 111_195;

/** A line through corners given in kilometres east and north, a point every 250 m. */
function line(corners: [number, number][]): Position[] {
  const route: Position[] = [];
  corners.slice(1).forEach(([east, north], index) => {
    const [fromEast, fromNorth] = corners[index] as [number, number];
    const steps = Math.round(Math.hypot(east - fromEast, north - fromNorth) * 4);
    for (let step = index === 0 ? 0 : 1; step <= steps; step++) {
      const eastKm = fromEast + ((east - fromEast) * step) / steps;
      const northKm = fromNorth + ((north - fromNorth) * step) / steps;
      route.push([(eastKm * 1000) / METRES_PER_DEGREE, (northKm * 1000) / METRES_PER_DEGREE]);
    }
  });

  return route;
}

/** North, east, south, then home to the west. */
const CLOCKWISE_SQUARE = line([
  [0, 0],
  [0, 6],
  [6, 6],
  [6, 0],
  [0, 0],
]);

function wind(windDirectionDegrees: number, windSpeedKmh: number): WeatherPoint {
  return {
    time: "2026-08-25T07:00:00Z",
    temperatureCelsius: 14,
    apparentTemperatureCelsius: 14,
    precipitationMillimetres: 0,
    precipitationProbabilityPercent: 0,
    windSpeedKmh,
    windDirectionDegrees,
    weatherCode: 1,
    cloudCoverPercent: 5,
  };
}

/** The winds spread evenly over the ride, first to last. */
function cellsOf(route: Position[], ...winds: WeatherPoint[]) {
  const total = cumulativeMetres(route).at(-1) ?? 0;

  return winds.map((point, index) => ({
    point,
    endMetres: (total * (index + 1)) / winds.length,
  }));
}

describe("loopDirection", () => {
  it("keeps the drawn direction when a steady wind pushes its last third home", () => {
    const direction = loopDirection(CLOCKWISE_SQUARE, cellsOf(CLOCKWISE_SQUARE, wind(90, 20)));

    expect(direction?.preferred).toBe("forward");
    expect(direction?.over).toBe("home");
    expect(direction?.preferredKmh).toBeCloseTo(15, 1);
    expect(direction?.otherKmh).toBeCloseTo(5, 1);
  });

  it("turns the loop round when the drawn way ends into a steady wind", () => {
    const direction = loopDirection(CLOCKWISE_SQUARE, cellsOf(CLOCKWISE_SQUARE, wind(270, 20)));

    expect(direction?.preferred).toBe("reverse");
    expect(direction?.over).toBe("home");
    expect(direction?.preferredKmh).toBeCloseTo(-5, 1);
    expect(direction?.otherKmh).toBeCloseTo(-15, 1);
  });

  it("puts the whole ride before the last third when the wind turns on the way", () => {
    // Behind the drawn way on its north and south legs, against it on the last:
    // the last third alone would turn it round.
    const turning = [wind(180, 30), wind(0, 0), wind(0, 30), wind(270, 20)];
    const direction = loopDirection(CLOCKWISE_SQUARE, cellsOf(CLOCKWISE_SQUARE, ...turning));

    expect(direction?.preferred).toBe("forward");
    expect(direction?.over).toBe("ride");
    expect(direction?.preferredKmh).toBeCloseTo(10, 1);
    expect(direction?.otherKmh).toBeCloseTo(0, 1);
  });

  it("has no preference in a wind too light to matter", () => {
    const light = DIRECTION_MARGIN_KMH - 1;

    expect(loopDirection(CLOCKWISE_SQUARE, cellsOf(CLOCKWISE_SQUARE, wind(270, light)))).toBeNull();
  });

  it("has no preference on an out-and-back, which is the same ride both ways", () => {
    const outAndBack = line([
      [0, 0],
      [0, 12],
      [0, 0],
    ]);

    expect(loopDirection(outAndBack, cellsOf(outAndBack, wind(0, 40)))).toBeNull();
  });

  it("says nothing about a route that ends somewhere else", () => {
    const oneWay = line([
      [0, 0],
      [0, 6],
      [6, 6],
    ]);

    expect(loopDirection(oneWay, cellsOf(oneWay, wind(270, 40)))).toBeNull();
  });

  it("has no preference without a forecast", () => {
    expect(loopDirection(CLOCKWISE_SQUARE, [])).toBeNull();
  });
});
