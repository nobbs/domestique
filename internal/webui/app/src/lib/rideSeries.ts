/**
 * A ride's recorded sensor series, laid onto the elevation profile's own axis.
 *
 * The service serves a series indexed by coordinate; the profile is sampled
 * evenly by distance, and drops the coordinates that carried no altitude. So
 * the two are never index-for-index, and a series plotted by index would sit
 * under the wrong ground. Both agree on distance from the start, which is the
 * axis this maps onto.
 */

import type { Position } from "../api/types";
import { cumulativeMetres, type Profile } from "./profile";

/** One series ready to draw: its values on the profile's own samples. */
export interface AlignedSeries {
  key: string;
  label: string;
  unit: string;
  /** How many decimals a reading is shown with. Absent reads as a whole number. */
  decimals?: number;
  colour: string;
  /** Whether zero is a reading of its own: drawn as a line, and a lead read with its sign. */
  signed?: boolean;
  values: (number | null)[];
}

/** A stretch of records a sensor dropped out over, by index, both ends included. */
export interface SensorDrop {
  from: number;
  to: number;
}

/**
 * The series with each short drop replaced by the straight line between the
 * records either side of it. The values passed in are left as they were served.
 */
export function joinShortDrops(values: (number | null)[], drops: SensorDrop[]): (number | null)[] {
  const joined = [...values];
  for (const { from, to } of drops) {
    const before = values[from - 1];
    const after = values[to + 1];
    if (typeof before !== "number" || typeof after !== "number") {
      continue;
    }
    for (let index = from; index <= to; index++) {
      joined[index] = before + ((after - before) * (index - from + 1)) / (to - from + 2);
    }
  }

  return joined;
}

/** The series with each long drop left blank, for a stretch too long to guess at. */
export function blankLongDrops(values: (number | null)[], drops: SensorDrop[]): (number | null)[] {
  const blanked = [...values];
  for (const { from, to } of drops) {
    blanked.fill(null, from, to + 1);
  }

  return blanked;
}

/** One reading of a series as its chip and the chart's tooltip both say it. */
export function formatSeriesReading(
  value: number,
  series: Pick<AlignedSeries, "unit" | "decimals" | "signed">,
): string {
  const decimals = series.decimals ?? 0;
  const text = value.toFixed(decimals);
  // A reading that rounds to nought carries no sign either way.
  if (Number(text) === 0) {
    return `${(0).toFixed(decimals)} ${series.unit}`;
  }

  return `${series.signed && value > 0 ? "+" : ""}${text} ${series.unit}`;
}

/**
 * The series averaged over the ground each profile sample stands for: every
 * reading from halfway back to halfway on, which is the stretch the sample is
 * drawn across.
 *
 * A ride records once a second and the profile holds a few hundred samples, so
 * a reading taken at one of them describes one second out of several hundred
 * metres — a single coasted second draws a cadence spike to zero across ground
 * the rider pedalled. The mean describes the stretch; the pick described the
 * instant it landed on.
 *
 * A gap the sensor left is still a gap: nulls are left out of the mean, and a
 * stretch whose records all read null draws as null rather than borrowing from
 * its neighbours. Only a stretch holding no record whatsoever — the samples sit
 * closer together than the ride recorded — falls back to the nearest reading,
 * which is what every sample was given before.
 */
export function alignSeries(
  values: (number | null)[],
  coordinates: Position[],
  profile: Profile,
): (number | null)[] {
  const distances = cumulativeMetres(coordinates);
  const samples = profile.samples;

  let cursor = 0;

  return samples.map((sample, index) => {
    const previous = samples[index - 1]?.distanceMetres;
    const next = samples[index + 1]?.distanceMetres;
    // The end buckets stop at the axis rather than reaching half a step past
    // it: the profile starts where the altitudes do, and a record from before
    // that carries no ground the chart draws, sensors or not.
    const from =
      previous === undefined ? sample.distanceMetres : (previous + sample.distanceMetres) / 2;
    const to = next === undefined ? sample.distanceMetres : (sample.distanceMetres + next) / 2;
    // The far end is closed, where every bucket before it is half open: the
    // last recorded second sits exactly on it and belongs to no later bucket.
    const last = next === undefined;

    while (cursor < distances.length && (distances[cursor] as number) < from) {
      cursor++;
    }
    let total = 0;
    let count = 0;
    let held = 0;
    // The cursor is consumed rather than copied: the buckets are contiguous and
    // never overlap, so a record read here belongs to no later one.
    while (
      cursor < distances.length &&
      (last ? (distances[cursor] as number) <= to : (distances[cursor] as number) < to)
    ) {
      held++;
      const value = values[cursor];
      if (value !== null && value !== undefined) {
        total += value;
        count++;
      }
      cursor++;
    }
    if (count > 0) {
      return total / count;
    }

    // A bucket holding records that all read null is a gap, and stays one. Only
    // a stretch with no record in it at all falls back to the nearest reading.
    return held > 0 ? null : (values[nearestIndex(distances, sample.distanceMetres)] ?? null);
  });
}

/** The index of the distance closest to metres, by binary search. */
function nearestIndex(distances: number[], metres: number): number {
  let low = 0;
  let high = distances.length - 1;
  while (low < high) {
    const middle = (low + high) >> 1;
    if ((distances[middle] ?? 0) < metres) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }
  const before = low - 1;
  if (before >= 0 && metres - (distances[before] ?? 0) < (distances[low] ?? 0) - metres) {
    return before;
  }

  return low;
}
