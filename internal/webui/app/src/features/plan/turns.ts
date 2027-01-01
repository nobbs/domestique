/** Where a plan's turn instructions lie on its line, for showing one on the map. */

import type { Position } from "../../api/types";
import { cumulativeMetres } from "../../lib/profile";
import { bearingBetween } from "../../lib/routeCues";
import { segmentAt } from "../../lib/windField";

/** How much of the line is lit either side of a turn. */
const REACH_METRES = 60;
/** How far before a turn its approach is read, and before the lit stretch's end its arrowhead. */
const APPROACH_METRES = 25;
const ARROW_METRES = 8;

/** A turn as it is ridden: the stretch through it, and the headings it arrives and ends with. */
export interface TurnPath {
  line: Position[];
  arriving: number;
  leaving: number;
}

/** The stretch of a line around the point `metres` along it, cut inside its segments. */
export function turnPath(coordinates: Position[], metres: number): TurnPath | null {
  if (coordinates.length < 2) {
    return null;
  }
  const distances = cumulativeMetres(coordinates);
  const at = (along: number) => pointAt(coordinates, distances, along);
  const start = Math.max(0, metres - REACH_METRES);
  const end = Math.min(distances.at(-1) ?? 0, metres + REACH_METRES);
  if (end <= start) {
    return null;
  }
  const leaving = bearingBetween(at(end - ARROW_METRES), at(end));

  return {
    line: [
      at(start),
      ...coordinates.filter((_, index) => {
        const along = distances[index] ?? 0;
        return along > start && along < end;
      }),
      at(end),
    ],
    arriving: metres > 1 ? bearingBetween(at(metres - APPROACH_METRES), at(metres)) : leaving,
    leaving,
  };
}

function pointAt(coordinates: Position[], distances: number[], metres: number): Position {
  const along = Math.max(0, metres);
  const index = segmentAt(distances, along);
  const from = coordinates[index] as Position;
  const to = coordinates[index + 1] as Position;
  const start = distances[index] ?? 0;
  const length = (distances[index + 1] ?? start) - start;
  const share = length > 0 ? Math.min(1, (along - start) / length) : 0;

  return [from[0] + (to[0] - from[0]) * share, from[1] + (to[1] - from[1]) * share];
}
