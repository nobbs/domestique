/**
 * The sensor series a ride recorded, drawn over its elevation profile.
 *
 * Nothing is fetched until the rider asks for it. A ride can hold twenty
 * thousand samples, so five series fetched to draw none of them would cost the
 * page more than the track it is already showing. The track names what there is
 * to ask for, and only that is offered.
 */

import { useQueries } from "@tanstack/react-query";
import { useMemo } from "react";
import { activitySeriesQuery } from "../../api/queries";
import { ApiError } from "../../api/request";
import type { ActivitySeriesName, ActivityTrack, Position } from "../../api/types";
import type { Profile } from "../../lib/profile";
import {
  type AlignedSeries,
  alignSeries,
  blankLongDrops,
  formatSeriesReading,
  joinShortDrops,
} from "../../lib/rideSeries";

/**
 * The series a ride can answer, in the order the chips read.
 *
 * Ordered by how often a ride actually carries one: heart rate and cadence are
 * on most rides, a power meter on almost none.
 */
export const RIDE_SERIES = [
  { key: "heartRate", label: "Heart rate", unit: "bpm", decimals: 0 },
  { key: "cadence", label: "Cadence", unit: "rpm", decimals: 0 },
  { key: "speed", label: "Speed", unit: "km/h", decimals: 1 },
  { key: "temperature", label: "Temperature", unit: "°C", decimals: 0 },
  { key: "power", label: "Power", unit: "W", decimals: 0 },
  { key: "targetPower", label: "Target power", unit: "W", decimals: 0 },
  {
    key: "aheadOfPrediction",
    label: "Ahead of prediction",
    unit: "min",
    decimals: 1,
    // Served in seconds; a lead of a few minutes reads better as minutes.
    perUnit: 60,
    signed: true,
    // Not "not recorded": a ride has none when it matched no route, rode its
    // route the other way round, or its route has no prediction.
    absentLabel: "not compared",
  },
] as const satisfies readonly SeriesDescriptor[];

/**
 * A drawable series on the ride page: the five a ride records, and the one this
 * service works out for a bicycle with no power meter.
 */
export type RideSeriesKey = ActivitySeriesName | "estimatedPower";

interface SeriesDescriptor {
  key: RideSeriesKey;
  label: string;
  unit: string;
  decimals: number;
  /** What the chip says when the ride has none. Absent reads "not recorded". */
  absentLabel?: string;
  /** How many served units make one shown, where the two differ. */
  perUnit?: number;
  signed?: boolean;
}

/**
 * The estimate is not one of the five: it is not a sensor's reading and it is
 * never fetched, riding in the track the page already holds.
 */
const ESTIMATED_POWER = {
  key: "estimatedPower",
  label: "Estimated power",
  unit: "W",
  decimals: 0,
} as const satisfies SeriesDescriptor;

/** Every chip the ride page can show, in the order they read. */
const CHIPS = [...RIDE_SERIES, ESTIMATED_POWER] as const satisfies readonly SeriesDescriptor[];

/** Its own token per series: five lines on one chart are a categorical encoding. */
const SERIES_COLOURS: Record<RideSeriesKey, string> = {
  estimatedPower: "var(--series-estimated-power)",
  heartRate: "var(--series-heart-rate)",
  cadence: "var(--series-cadence)",
  speed: "var(--series-speed)",
  temperature: "var(--series-temperature)",
  power: "var(--series-power)",
  targetPower: "var(--series-target-power)",
  aheadOfPrediction: "var(--series-ahead-of-prediction)",
};

/**
 * Where one series has got to, which is what its chip says out loud.
 *
 * `absent` and `unavailable` are kept apart deliberately: the ride recorded no
 * such series is an answer about the ride, and the service could not be asked
 * is an answer about right now. A chip that said "not recorded" for a failed
 * request would tell the rider something false about their own bicycle.
 */
export type SeriesState = "off" | "loading" | "drawn" | "absent" | "unavailable";

export interface RideSeriesResult {
  drawn: AlignedSeries[];
  states: Record<RideSeriesKey, SeriesState>;
}

/**
 * The series the rider asked for, sampled onto the profile's own axis.
 *
 * A ride that recorded none of a series answers not found, which arrives here
 * as `absent` — a chip that stays off and says why, rather than an error the
 * page has to apologise for.
 */
export function useRideSeries(
  id: string | null,
  shown: ReadonlySet<RideSeriesKey>,
  coordinates: Position[],
  profile: Profile | null,
  /** The estimate off the ride's track, which the page already holds. */
  estimates?: (number | null)[],
): RideSeriesResult {
  const results = useQueries({
    queries: RIDE_SERIES.map((series) => ({
      ...activitySeriesQuery(id ?? "", series.key),
      enabled: id !== null && shown.has(series.key),
    })),
  });

  return useMemo(() => {
    const drawn: AlignedSeries[] = [];
    const states = {} as Record<RideSeriesKey, SeriesState>;
    RIDE_SERIES.forEach((series, index) => {
      const result = results[index];
      if (!shown.has(series.key)) {
        states[series.key] = "off";

        return;
      }
      if (result?.isError) {
        const notFound = result.error instanceof ApiError && result.error.isNotFound;
        states[series.key] = notFound ? "absent" : "unavailable";

        return;
      }
      const data = result?.data;
      if (!data || !profile) {
        states[series.key] = "loading";

        return;
      }
      states[series.key] = "drawn";
      const descriptor: SeriesDescriptor = series;
      const perUnit = descriptor.perUnit ?? 1;
      const { values, shortDrops = [], longDrops = [] } = data;
      const line = blankLongDrops(joinShortDrops(values, shortDrops), longDrops);
      drawn.push({
        key: series.key,
        label: series.label,
        unit: series.unit,
        decimals: series.decimals,
        colour: SERIES_COLOURS[series.key],
        ...(descriptor.signed ? { signed: true } : {}),
        values: alignSeries(
          perUnit === 1 ? line : line.map((value) => (value === null ? null : value / perUnit)),
          coordinates,
          profile,
        ),
      });
    });

    // The estimate has no request of its own to be waiting on: it arrived with
    // the track, so a ride that has one can draw it the moment there is an axis.
    const key = ESTIMATED_POWER.key;
    if (!shown.has(key)) {
      states[key] = "off";
    } else if (!profile) {
      states[key] = "loading";
    } else if (!estimates) {
      states[key] = "absent";
    } else {
      states[key] = "drawn";
      drawn.push({
        ...ESTIMATED_POWER,
        colour: SERIES_COLOURS[key],
        values: alignSeries(estimates, coordinates, profile),
      });
    }

    return { drawn, states };
    // The query results are read by index; their identities are what changes.
  }, [results, shown, coordinates, profile, estimates]);
}

/** The series there is something to draw of, in the order the chips read. */
export function offeredSeries(track: ActivityTrack | undefined): RideSeriesKey[] {
  return CHIPS.map((series) => series.key).filter((key) =>
    key === ESTIMATED_POWER.key
      ? track?.estimatedPowerWatts !== undefined
      : (track?.availableSeries?.includes(key) ?? false),
  );
}

export interface SeriesChipsProps {
  /** The series this ride holds. Any other has no chip. */
  offered: readonly RideSeriesKey[];
  states: Record<RideSeriesKey, SeriesState>;
  drawn: AlignedSeries[];
  /** Which sample the shared cursor is on, or null when nothing is hovered. */
  activeIndex: number | null;
  onToggle: (series: RideSeriesKey) => void;
}

/**
 * One chip per series the ride holds: what it is, in its own colour. What it
 * read under the shared cursor is shown by the chart's tooltip and only spoken
 * here.
 */
export function SeriesChips({ offered, states, drawn, activeIndex, onToggle }: SeriesChipsProps) {
  return (
    <div className="flex flex-wrap gap-1.5">
      {CHIPS.filter((series) => offered.includes(series.key)).map((series) => {
        const state = states[series.key];
        const drawing = drawn.find((one) => one.key === series.key);
        const value = drawing && activeIndex !== null ? drawing.values[activeIndex] : null;
        const reading = chipReading(state, value, series);

        return (
          <button
            key={series.key}
            type="button"
            onClick={() => onToggle(series.key)}
            // What the rider asked for, whatever came of it: a chip whose
            // series turned out absent must not read as one never pressed,
            // since pressing it again is what puts it away.
            aria-pressed={state !== "off"}
            className="relative flex items-center gap-1.5 rounded-full bg-[var(--muted)] px-2.5 py-1 text-[var(--ink-2)] text-xs hover:text-[var(--ink)] aria-pressed:font-medium"
            // Pressed, the chip is washed in its series' own colour, the way
            // the sensor tiles are; off, it sits on the muted ground.
            style={
              state !== "off"
                ? {
                    color: SERIES_COLOURS[series.key],
                    background: `color-mix(in oklab, ${SERIES_COLOURS[series.key]} 12%, transparent)`,
                  }
                : undefined
            }
          >
            {/*
             * Filled while the series is drawn, hollow while it is not: the
             * chip has to say which it is with no cursor anywhere on the ride,
             * and a background tint alone is too quiet to carry that.
             */}
            <span
              aria-hidden="true"
              className="h-2 w-2 rounded-full border-2"
              // The chip's colour is which series it is, so it is the same
              // information the line carries and is exempted with it.
              style={{
                borderColor: SERIES_COLOURS[series.key],
                background: drawing ? SERIES_COLOURS[series.key] : "transparent",
                forcedColorAdjust: "none",
              }}
            />
            <span>{series.label}</span>{" "}
            {reading ? (
              // The chart's tooltip shows the same reading but is hidden from
              // assistive technology, so this is the only place it is spoken.
              <span className={state === "drawn" ? "sr-only" : "text-[var(--ink-2)]"}>
                {reading}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}

/**
 * What a chip says after its name: the reading under the cursor, or the state
 * that explains why there is none.
 */
function chipReading(
  state: SeriesState,
  value: number | null | undefined,
  series: SeriesDescriptor,
): string {
  if (state === "absent") {
    return series.absentLabel ?? "not recorded";
  }
  if (state === "unavailable") {
    return "unavailable";
  }
  if (state === "loading") {
    return "…";
  }
  if (state === "off" || value === null || value === undefined) {
    return "";
  }

  return formatSeriesReading(value, series);
}
