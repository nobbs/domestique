import { describe, expect, it } from "vitest";
import { insideRegions, outsideShape, regionsBox } from "./regions";

const square = (west: number, south: number, east: number, north: number) => [
  [west, south],
  [east, south],
  [east, north],
  [west, north],
  [west, south],
];

describe("insideRegions", () => {
  const borders = [
    { region: "a", polygons: [[square(0, 0, 10, 10), square(4, 4, 6, 6)]] },
    { region: "b", polygons: [[square(10, 0, 20, 10)], [square(30, 0, 40, 10)]] },
  ];

  it.each([
    ["inside the first", 1, 1, true],
    ["in its hole", 5, 5, false],
    ["inside the second", 15, 5, true],
    ["inside a second polygon", 35, 5, true],
    ["between two polygons", 25, 5, false],
    ["north of everything", 5, 11, false],
  ])("tells a point %s", (_, longitude, latitude, inside) => {
    expect(insideRegions({ longitude, latitude }, borders)).toBe(inside);
  });

  it("holds nothing where no region has a border", () => {
    expect(insideRegions({ longitude: 1, latitude: 1 }, [])).toBe(false);
  });
});

describe("outsideShape", () => {
  it("cuts neighbours out of the world as one shape, without the border they share", () => {
    const shape = outsideShape([
      { region: "a", polygons: [[square(0, 0, 11, 10)]] },
      { region: "b", polygons: [[square(10, 0, 20, 10)]] },
    ]);

    expect(shape?.area).toHaveLength(1);
    expect(shape?.area[0]).toHaveLength(2);
    expect(shape?.border).toHaveLength(1);
    const across = shape?.border.flat().filter(([x, y]) => x > 0 && x < 20 && y > 0 && y < 10);
    expect(across).toEqual([]);
  });

  it("covers the whole world where no region has a border", () => {
    expect(outsideShape([])?.border).toEqual([]);
    expect(outsideShape([])?.area).toHaveLength(1);
  });
});

describe("regionsBox", () => {
  it("holds every polygon of every region", () => {
    expect(
      regionsBox([
        { region: "a", polygons: [[square(5, 40, 10, 50)], [square(12, 41, 13, 42)]] },
        { region: "b", polygons: [[square(-2, 45, 1, 55)]] },
      ]),
    ).toEqual([-2, 40, 13, 55]);
  });

  it("is null where no region has a border", () => {
    expect(regionsBox([])).toBeNull();
  });
});
