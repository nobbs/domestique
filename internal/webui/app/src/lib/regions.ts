/** The enabled regions as the planner's map needs them: what lies outside, and whether a point does. */

import polygonClipping from "polygon-clipping";
import type { BoundingBox, RegionBorder } from "../api/types";

type Pair = [number, number];
type MultiPolygon = Pair[][][];

/** A GeoJSON shape for everything outside the regions, and the lines around them. */
export interface OutsideShape {
  area: MultiPolygon;
  border: Pair[][];
}

/** The square Web Mercator can draw. */
const WORLD: Pair[] = [
  [-180, -85],
  [180, -85],
  [180, 85],
  [-180, 85],
  [-180, -85],
];

function ringHolds(ring: number[][], longitude: number, latitude: number): boolean {
  let inside = false;
  for (let index = 0, before = ring.length - 1; index < ring.length; before = index++) {
    const [x = 0, y = 0] = ring[index] ?? [];
    const [px = 0, py = 0] = ring[before] ?? [];
    if (y > latitude !== py > latitude && longitude < x + ((latitude - y) / (py - y)) * (px - x)) {
      inside = !inside;
    }
  }
  return inside;
}

/** Whether a point lies in any of the regions; a polygon's later rings are holes in it. */
export function insideRegions(
  { longitude, latitude }: { longitude: number; latitude: number },
  borders: RegionBorder[],
): boolean {
  return borders.some(({ polygons }) =>
    polygons.some(
      (rings) => rings.filter((ring) => ringHolds(ring, longitude, latitude)).length % 2 === 1,
    ),
  );
}

/**
 * Everything outside the regions taken as one, so a border two of them share is not drawn.
 * Null where `polygon-clipping` gives up on their edges: the map then goes without its shade.
 */
export function outsideShape(borders: RegionBorder[]): OutsideShape | null {
  const shapes = borders.map(({ polygons }) => polygons as MultiPolygon);
  try {
    const enabled = polygonClipping.union([], ...shapes);

    return { area: polygonClipping.difference([WORLD], enabled), border: enabled.flat() };
  } catch {
    return null;
  }
}

/** The box around all of the regions, or null where none has a border. */
export function regionsBox(borders: RegionBorder[]): BoundingBox | null {
  // A polygon's first ring is its outline; the later ones are holes inside it.
  const outline = borders.flatMap(({ polygons }) => polygons.flatMap(([ring = []]) => ring));
  if (outline.length === 0) {
    return null;
  }
  const box: BoundingBox = [180, 90, -180, -90];
  for (const [longitude = 0, latitude = 0] of outline) {
    box[0] = Math.min(box[0], longitude);
    box[1] = Math.min(box[1], latitude);
    box[2] = Math.max(box[2], longitude);
    box[3] = Math.max(box[3], latitude);
  }
  return box;
}
