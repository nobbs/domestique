/**
 * One line saying which way round the wind favours riding a loop. Draws nothing
 * when there is no preference; the course sent to the device never changes.
 */

import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { weatherQuery } from "../../api/queries";
import type { Position } from "../../api/types";
import type { ForecastSample } from "../../lib/forecastSamples";
import { buildCells } from "./forecastCells";
import { type LoopDirection, loopDirection } from "./loopDirection";

function windAlong(kmh: number): string {
  const rounded = Math.round(Math.abs(kmh));
  if (rounded === 0) {
    return "0 km/h";
  }

  return `${rounded} km/h ${kmh > 0 ? "tailwind" : "headwind"}`;
}

function figures({ over, preferredKmh, otherKmh }: LoopDirection): string {
  const stretch = over === "home" ? "on the last third" : "over the whole ride";

  return `: ${windAlong(preferredKmh)} ${stretch}, not ${windAlong(otherKmh)}`;
}

export function LoopWindHint({
  samples,
  coordinates,
}: {
  samples: ForecastSample[];
  coordinates: Position[];
}) {
  const forecast = useQuery({ ...weatherQuery(samples), enabled: samples.length > 0 });
  const direction = useMemo(
    () =>
      forecast.data
        ? loopDirection(coordinates, buildCells(samples, forecast.data.points, coordinates))
        : null,
    [samples, forecast.data, coordinates],
  );

  if (!direction) {
    return null;
  }

  return (
    <p className="text-xs text-[var(--ink)]">
      Wind favours {direction.preferred === "forward" ? "the way drawn" : "the other way round"}
      {/* The dock's height is fixed, so a second line would come out of the tiles. */}
      <span className="@max-2xl:sr-only">{figures(direction)}</span>
    </p>
  );
}
