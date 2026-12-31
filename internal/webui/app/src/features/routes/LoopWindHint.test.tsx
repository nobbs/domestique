import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { weatherQuery } from "../../api/queries";
import type { Position } from "../../api/types";
import { forecastSamples } from "../../lib/forecastSamples";
import { seedQuery } from "../../test/seedQuery";
import { LoopWindHint } from "./LoopWindHint";

/** A square ridden east, north, west and home to the south. */
const LOOP: Position[] = [
  [0, 0],
  [0.1, 0],
  [0.1, 0.1],
  [0, 0.1],
  [0, 0],
];

type Wind = [fromDegrees: number, kmh: number];

/** The hint for the loop, with one reading at each corner. */
function renderHint(winds: Wind[]) {
  const samples = forecastSamples(
    LOOP,
    LOOP.map((_, index) => index * 1800),
    new Date("2026-08-25T07:00:00Z"),
  );
  expect(samples).toHaveLength(winds.length);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, weatherQuery(samples).queryKey, {
    points: winds.map(([windDirectionDegrees, windSpeedKmh], index) => ({
      time: samples[index]?.arrivalAt.toISOString() ?? "",
      temperatureCelsius: 14,
      apparentTemperatureCelsius: 14,
      precipitationMillimetres: 0,
      precipitationProbabilityPercent: 0,
      windSpeedKmh,
      windDirectionDegrees,
      weatherCode: 1,
      cloudCoverPercent: 5,
    })),
  });

  return render(
    <QueryClientProvider client={client}>
      <LoopWindHint samples={samples} coordinates={LOOP} />
    </QueryClientProvider>,
  );
}

const steady = (wind: Wind): Wind[] => LOOP.map(() => wind);

describe("LoopWindHint", () => {
  it("keeps the drawn way when it ends with the wind", () => {
    renderHint(steady([0, 20]));

    expect(screen.getByText(/^Wind favours/)).toHaveTextContent(
      "Wind favours the way drawn: 15 km/h tailwind on the last third, not 5 km/h tailwind",
    );
  });

  it("turns the loop round when the drawn way ends into the wind", () => {
    renderHint(steady([180, 20]));

    expect(screen.getByText(/^Wind favours/)).toHaveTextContent(
      "Wind favours the other way round: 5 km/h headwind on the last third, not 15 km/h headwind",
    );
  });

  it("speaks of the whole ride when the wind turns on the way", () => {
    // Behind the drawn way on its way east, then again on its way west.
    renderHint([
      [270, 30],
      [270, 0],
      [90, 30],
      [90, 0],
      [0, 0],
    ]);

    expect(screen.getByText(/^Wind favours/)).toHaveTextContent(
      "Wind favours the way drawn: 15 km/h tailwind over the whole ride, not 0 km/h",
    );
  });

  it("draws nothing in a wind too light to matter", () => {
    const { container } = renderHint(steady([180, 3]));

    expect(container).toBeEmptyDOMElement();
  });
});
