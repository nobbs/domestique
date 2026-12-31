/**
 * Which way round a loop to ride it, from the wind forecast along it. The rule
 * and its reasons are docs/specs/measurement.md, "Which way round a loop".
 */

import type { Position } from "../../api/types";
import { cumulativeMetres } from "../../lib/profile";
import { bearingBetween, routeCues } from "../../lib/routeCues";
import { windRelation } from "../../lib/wind";
import type { Cell } from "./forecastCells";

/** The share of the ride, at its end, that counts as the way home. */
export const HOME_SHARE = 1 / 3;

/** How far apart the two directions must be, in km/h along the road, to prefer one. */
export const DIRECTION_MARGIN_KMH = 5;

export interface LoopDirection {
  preferred: "forward" | "reverse";
  /** The stretch the two figures are averaged over. */
  over: "ride" | "home";
  /** Mean wind along the road in the preferred direction, positive as tailwind. */
  preferredKmh: number;
  /** The same for the other direction. */
  otherKmh: number;
}

type WindCell = Pick<Cell, "endMetres" | "point">;

/** Mean along-road wind over the whole ride and over its last `HOME_SHARE`. */
function alongMeans(
  coordinates: Position[],
  distances: number[],
  cells: WindCell[],
): { ride: number; home: number } {
  const total = distances[distances.length - 1] ?? 0;
  const homeFrom = total * (1 - HOME_SHARE);
  let ride = 0;
  let home = 0;
  let cellIndex = 0;

  for (let index = 0; index < coordinates.length - 1; index++) {
    const from = coordinates[index] as Position;
    const to = coordinates[index + 1] as Position;
    const startMetres = distances[index] ?? 0;
    const endMetres = distances[index + 1] ?? 0;
    const midMetres = (startMetres + endMetres) / 2;
    while (cellIndex < cells.length - 1 && midMetres > (cells[cellIndex]?.endMetres ?? 0)) {
      cellIndex++;
    }
    const point = cells[cellIndex]?.point;
    if (!point || endMetres <= startMetres) {
      continue;
    }
    const along =
      windRelation(bearingBetween(from, to), point.windDirectionDegrees).componentKmhPerKmh *
      point.windSpeedKmh;
    ride += along * (endMetres - startMetres);
    home += along * Math.max(endMetres - Math.max(startMetres, homeFrom), 0);
  }

  return { ride: ride / total, home: home / (total * HOME_SHARE) };
}

/**
 * The direction the wind favours, or null for no preference: a route that is
 * not a loop, or one whose two directions score within the margin.
 */
export function loopDirection(coordinates: Position[], cells: WindCell[]): LoopDirection | null {
  if (cells.length === 0 || !routeCues(coordinates)?.sharedTerminal) {
    return null;
  }
  const reversed = [...coordinates].reverse();
  const forward = alongMeans(coordinates, cumulativeMetres(coordinates), cells);
  const reverse = alongMeans(reversed, cumulativeMetres(reversed), cells);

  for (const over of ["ride", "home"] as const) {
    const difference = forward[over] - reverse[over];
    if (Math.abs(difference) >= DIRECTION_MARGIN_KMH) {
      return difference > 0
        ? { preferred: "forward", over, preferredKmh: forward[over], otherKmh: reverse[over] }
        : { preferred: "reverse", over, preferredKmh: reverse[over], otherKmh: forward[over] };
    }
  }

  return null;
}
