/**
 * The chips that turn a ride's series on: which a ride is offered, and what
 * each one shows and speaks.
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ActivityTrack, Position } from "../../api/types";
import { buildActivityProfile } from "../../lib/profile";
import type { AlignedSeries } from "../../lib/rideSeries";
import {
  offeredSeries,
  type RideSeriesKey,
  SeriesChips,
  type SeriesState,
  useRideSeries,
} from "./RideSeries";

/** Every series off, which is where a ride page starts. */
function allOff(): Record<RideSeriesKey, SeriesState> {
  return {
    heartRate: "off",
    cadence: "off",
    speed: "off",
    temperature: "off",
    power: "off",
    targetPower: "off",
    estimatedPower: "off",
    aheadOfPrediction: "off",
  };
}

const EVERY = Object.keys(allOff()) as RideSeriesKey[];

function heartRate(values: (number | null)[]): AlignedSeries {
  return {
    key: "heartRate",
    label: "Heart rate",
    unit: "bpm",
    colour: "var(--series-heart-rate)",
    values,
  };
}

describe("the ride's series chips", () => {
  it("offers only the series the ride holds", () => {
    render(
      <SeriesChips
        offered={["heartRate", "power"]}
        states={allOff()}
        drawn={[]}
        activeIndex={null}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getAllByRole("button").map((chip) => chip.textContent?.trim())).toEqual([
      "Heart rate",
      "Power",
    ]);
  });

  it("reads what a ride holds off its track", () => {
    const track: ActivityTrack = { coordinates: [], state: "stored" };

    expect(offeredSeries({ ...track, availableSeries: ["power", "heartRate"] })).toEqual([
      "heartRate",
      "power",
    ]);
    expect(
      offeredSeries({ ...track, availableSeries: ["speed"], estimatedPowerWatts: [null, 214] }),
    ).toEqual(["speed", "estimatedPower"]);
    expect(offeredSeries({ ...track, availableSeries: [] })).toEqual([]);
    expect(offeredSeries(undefined)).toEqual([]);
  });

  it("offers every series and asks for the one that is pressed", async () => {
    const onToggle = vi.fn();
    render(
      <SeriesChips
        offered={EVERY}
        states={allOff()}
        drawn={[]}
        activeIndex={null}
        onToggle={onToggle}
      />,
    );

    expect(screen.getAllByRole("button")).toHaveLength(8);
    await userEvent.click(screen.getByRole("button", { name: /Heart rate/ }));

    expect(onToggle).toHaveBeenCalledWith("heartRate");
  });

  // The chart's tooltip is hidden from assistive technology, so the chip has to
  // speak the reading although it no longer shows it.
  it("speaks the reading at the shared cursor without showing it", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), heartRate: "drawn" }}
        drawn={[heartRate([120, 148])]}
        activeIndex={1}
        onToggle={vi.fn()}
      />,
    );

    const chip = screen.getByRole("button", { name: /Heart rate/ });
    expect(chip).toHaveAttribute("aria-pressed", "true");
    expect(chip).toHaveAccessibleName("Heart rate 148 bpm");
    expect(screen.getByText("148 bpm")).toHaveClass("sr-only");
  });

  // A gap under the cursor says nothing rather than reading as a zero.
  it("says nothing where the series has a gap", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), heartRate: "drawn" }}
        drawn={[heartRate([120, null])]}
        activeIndex={1}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: /Heart rate/ }).textContent).not.toMatch(/\d/);
  });

  // A bicycle with no meter is answered plainly, not with an error the rider
  // has to interpret.
  it("says a series the ride never recorded is not there", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), power: "absent" }}
        drawn={[]}
        activeIndex={null}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: /Power/ }).textContent).toContain("not recorded");
    // Still pressed: the rider asked for it, and pressing it again is what
    // puts it away.
    expect(screen.getByRole("button", { name: /Power/ })).toHaveAttribute("aria-pressed", "true");
  });

  it("reads the lead over the prediction with its sign", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), aheadOfPrediction: "drawn" }}
        drawn={[
          {
            key: "aheadOfPrediction",
            label: "Ahead of prediction",
            unit: "min",
            decimals: 1,
            signed: true,
            colour: "var(--series-ahead-of-prediction)",
            values: [0, -3.24],
          },
        ]}
        activeIndex={1}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: /Ahead of prediction/ }).textContent).toContain(
      "-3.2 min",
    );
  });

  // A ride with nothing to compare shows the absence, never a flat zero.
  it("says a ride with no prediction to compare against was not compared", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), aheadOfPrediction: "absent" }}
        drawn={[]}
        activeIndex={null}
        onToggle={vi.fn()}
      />,
    );

    const chip = screen.getByRole("button", { name: /Ahead of prediction/ });
    expect(chip.textContent).toContain("not compared");
    expect(chip.textContent).not.toMatch(/\d/);
  });

  // A service that could not be asked says so. Reading a 503 as "not recorded"
  // would tell the rider something false about their own bicycle.
  it("tells a series the ride never recorded from one it could not ask for", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), cadence: "unavailable" }}
        drawn={[]}
        activeIndex={null}
        onToggle={vi.fn()}
      />,
    );

    const chip = screen.getByRole("button", { name: /Cadence/ });
    expect(chip.textContent).toContain("unavailable");
    expect(chip.textContent).not.toContain("not recorded");
  });

  it("marks a series still being fetched as pressed", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), cadence: "loading" }}
        drawn={[]}
        activeIndex={null}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: /Cadence/ })).toHaveAttribute("aria-pressed", "true");
  });

  // Its own chip and its own colour: an estimate from a physics model must
  // never be read as the measurement the power chip carries.
  it("keeps the estimate apart from measured power", () => {
    render(
      <SeriesChips
        offered={EVERY}
        states={{ ...allOff(), estimatedPower: "drawn" }}
        drawn={[
          {
            key: "estimatedPower",
            label: "Estimated power",
            unit: "W",
            decimals: 0,
            colour: "var(--series-estimated-power)",
            values: [180, 214],
          },
        ]}
        activeIndex={1}
        onToggle={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: /Estimated power/ }).textContent).toContain("214 W");
    expect(screen.getByRole("button", { name: /^Power/ }).textContent).not.toContain("214");
  });
});

describe("a ride's series on the chart", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("is drawn straight across a short drop and left blank over a long one", async () => {
    const coordinates: Position[] = [
      [8.4, 49, 100],
      [8.5, 49, 120],
      [8.6, 49, 140],
      [8.7, 49, 160],
      [8.8, 49, 180],
    ];
    const profile = buildActivityProfile(coordinates, 5);
    const shown = new Set<RideSeriesKey>(["power"]);
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({
          series: "power",
          values: [200, 0, 220, 0, 220],
          shortDrops: [{ from: 1, to: 1 }],
          longDrops: [{ from: 3, to: 3 }],
        }),
      ),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const { result } = renderHook(() => useRideSeries("1", shown, coordinates, profile), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });

    await waitFor(() => expect(result.current.states.power).toBe("drawn"));
    expect(result.current.drawn[0]?.values).toEqual([200, 210, 220, null, 220]);
  });
});
