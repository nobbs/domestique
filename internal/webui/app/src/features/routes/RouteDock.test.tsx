/**
 * The rail dock: two stops sharing one fixed height, and the pill it folds to.
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { weatherQuery } from "../../api/queries";
import { riddenOn } from "../../lib/rideHistory";
import {
  climbs,
  coordinates,
  profile,
  riddenRides,
  rideStart,
  route,
  surface,
  weatherSamples,
} from "../../storybook/fixtures";
import { seedQuery } from "../../test/seedQuery";
import { RouteDock, type RouteDockProps } from "./RouteDock";

const narrowViewport = vi.hoisted(() => ({ value: false }));
vi.mock("../../lib/mediaQuery", async (original) => ({
  ...(await original<typeof import("../../lib/mediaQuery")>()),
  useNarrowViewport: () => narrowViewport.value,
}));

/** Every prop the dock needs, so a test names only the one it is about. */
function dockProps(overrides: Partial<RouteDockProps> = {}): RouteDockProps {
  return {
    title: route.title,
    profile,
    distanceMetres: route.distanceMetres,
    ascentMetres: route.ascentMetres,
    surface,
    climbs,
    onSelectClimb: vi.fn(),
    coordinates,
    samples: weatherSamples,
    startAt: new Date(rideStart.getTime() - 60 * 60_000),
    onStartAtChange: vi.fn(),
    movingSeconds: route.movingSeconds,
    activeMetres: null,
    onActiveChange: vi.fn(),
    zoomWindow: null,
    onZoomChange: vi.fn(),
    highlight: null,
    onHighlightChange: vi.fn(),
    measure: null,
    onMeasureChange: vi.fn(),
    rides: [],
    open: true,
    onOpenChange: vi.fn(),
    ...overrides,
  };
}

/** The dock with the open state its page would hold. */
function ControlledDock(overrides: Partial<RouteDockProps>) {
  const [open, setOpen] = useState(true);
  return <RouteDock {...dockProps({ ...overrides, open, onOpenChange: setOpen })} />;
}

function renderDock(overrides: Partial<RouteDockProps> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, weatherQuery(weatherSamples).queryKey, {
    points: weatherSamples.map((sample, index) => ({
      time: sample.arrivalAt.toISOString(),
      temperatureCelsius: 14 + index,
      apparentTemperatureCelsius: 12 + index,
      precipitationMillimetres: 0,
      precipitationProbabilityPercent: 5,
      windSpeedKmh: 10,
      windDirectionDegrees: 180,
      weatherCode: 1,
      cloudCoverPercent: 30,
    })),
  });

  const props = dockProps(overrides);

  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <RouteDock {...props} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("RouteDock", () => {
  it("switches stops by clicking the rail", () => {
    renderDock();

    expect(screen.getByRole("img", { name: /^Elevation profile of / })).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: /^Forecast along the way/ })).toBeNull();

    // Tabs.Tab activates from its own onClick handler, not a pointer
    // sequence, so a plain click event reaches the same code user-event does.
    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    expect(screen.queryByRole("img", { name: /^Elevation profile of / })).toBeNull();
    expect(screen.getByRole("tab", { name: /Forecast/ })).toHaveAttribute("aria-selected", "true");
  });

  it("switches stops by arrow key then activation", async () => {
    const user = userEvent.setup();
    renderDock();

    const profileTab = screen.getByRole("tab", { name: /Profile/ });
    const forecastTab = screen.getByRole("tab", { name: /Forecast/ });
    profileTab.focus();
    await user.keyboard("{ArrowDown}");
    expect(forecastTab).toHaveFocus();
    await user.keyboard("{Enter}");

    expect(forecastTab).toHaveAttribute("aria-selected", "true");
  });

  it("gives both stops the same fixed-height wrapper", () => {
    const { container } = renderDock();

    const wrapper = container.querySelector(".h-52");
    expect(wrapper).not.toBeNull();

    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    expect(container.querySelector(".h-52")).toBe(wrapper);
  });

  it("shows the hover readout on the profile line while a position is active", () => {
    renderDock({ activeMetres: 500 });

    expect(screen.getByLabelText("Elevation summary")).toHaveTextContent(/%/);
  });

  it("lists the steepness bands behind the profile info control", async () => {
    const user = userEvent.setup();
    renderDock();

    await user.click(screen.getByRole("button", { name: "More about this" }));

    expect(await screen.findByText("Steepness")).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Up" })).toBeInTheDocument();
  });

  it("shows the forecast resolution sentence behind its info control", async () => {
    const user = userEvent.setup();
    renderDock();
    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    await user.click(screen.getByRole("button", { name: "More about this" }));

    expect(await screen.findByText(/resolution/)).toBeInTheDocument();
  });

  it("has nothing behind an info control when there is no forecast to describe", () => {
    renderDock({ samples: [] });
    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    expect(screen.queryByRole("button", { name: "More about this" })).not.toBeInTheDocument();
  });

  it("says which way round the wind favours a loop, on the forecast stop", () => {
    // The last leg runs due south, into the seeded 10 km/h southerly.
    const corners: [number, number][] = [
      [8, 49],
      [8.02, 49],
      [8.02, 49.01],
      [8, 49.01],
      [8, 49],
    ];
    renderDock({ coordinates: corners });
    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    expect(screen.getByText(/^Wind favours/)).toHaveTextContent(
      "Wind favours the other way round: 1 km/h headwind on the last third, not 6 km/h headwind",
    );
  });

  it("gives a route that is not a loop no such hint", () => {
    renderDock();
    fireEvent.click(screen.getByRole("tab", { name: /Forecast/ }));

    expect(screen.queryByText(/Wind favours/)).toBeNull();
  });

  it("folds to a strip with only the two stop buttons, reopening on the chosen stop", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(client, weatherQuery(weatherSamples).queryKey, { points: [] });

    render(
      <QueryClientProvider client={client}>
        <ControlledDock startAt={null} />
      </QueryClientProvider>,
    );

    await user.click(screen.getByRole("button", { name: "Hide the route detail" }));
    const strip = screen.getByRole("group", { name: "Route detail, folded" });
    expect(strip).toBeInTheDocument();
    expect(within(strip).getAllByRole("button")).toHaveLength(2);
    expect(screen.getByRole("button", { name: /^Show the profile/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Show the forecast/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show the route detail" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /^Show the forecast/ }));
    expect(screen.getByRole("tab", { name: /Forecast/ })).toHaveAttribute("aria-selected", "true");
  });

  // jsdom does no real CSS layout, so this cannot exercise the browser bug
  // itself — a grid item's default min-width let the chart hold its old,
  // wider size open across the sidebar rather than shrinking back — only
  // guard the class that stops it recurring.
  it("keeps the chart's wrapper shrinkable so folding the climbs cannot wedge it open", () => {
    renderDock();

    const wrapper = screen
      .getByRole("img", { name: /^Elevation profile of / })
      .closest(".relative.min-w-0");

    expect(wrapper).not.toBeNull();
  });

  it("puts the zoom-back control on the profile line, not a second one under the chart", () => {
    const zoomWindow = { startMetres: 0, endMetres: 1_000 };
    const { container } = renderDock({ zoomWindow });

    const zoomBacks = [...container.querySelectorAll("button")].filter((button) =>
      (button.textContent ?? "").startsWith("Whole route"),
    );
    expect(zoomBacks).toHaveLength(1);
    expect(
      within(screen.getByLabelText("Elevation summary").parentElement as HTMLElement).getByText(
        "Whole route",
        { exact: false },
      ),
    ).toBeInTheDocument();
  });

  it("folds the climbs list to a chip and back", async () => {
    const user = userEvent.setup();
    renderDock();

    const hide = screen.getByRole("button", { name: /^Hide \d+ climbs?$/ });
    expect(screen.getAllByRole("listitem")).toHaveLength(climbs.length);

    await user.click(hide);

    const show = screen.getByRole("button", { name: /^Show \d+ climbs?$/ });
    expect(show).toBeInTheDocument();
    expect(screen.queryByRole("listitem")).toBeNull();

    await user.click(show);

    expect(screen.getByRole("button", { name: /^Hide \d+ climbs?$/ })).toBeInTheDocument();
    expect(screen.getAllByRole("listitem")).toHaveLength(climbs.length);
  });

  // The stop is the whole answer to "has this been ridden": a route with no
  // rides behind it has no tab to press rather than a tab onto nothing.
  it("offers a rides stop only for a route somebody has ridden", () => {
    renderDock();

    expect(screen.queryByRole("tab", { name: /Rides/ })).toBeNull();

    cleanup();
    renderDock({ rides: riddenOn(riddenRides, route) });
    fireEvent.click(screen.getByRole("tab", { name: /Rides/ }));

    expect(screen.getByText(`Ridden ${riddenRides.length} times`)).toBeInTheDocument();
    expect(
      within(screen.getByRole("list", { name: "Ride history" })).getAllByRole("link"),
    ).toHaveLength(riddenRides.length);
  });

  it("reopens on the rides stop from the folded strip", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(client, weatherQuery(weatherSamples).queryKey, { points: [] });

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <ControlledDock rides={riddenOn(riddenRides, route)} />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await user.click(screen.getByRole("button", { name: "Hide the route detail" }));
    await user.click(screen.getByRole("button", { name: "Show the ride history, 3" }));

    expect(screen.getByRole("tab", { name: /Rides/ })).toHaveAttribute("aria-selected", "true");
  });

  // Opening the next route reuses this dock, and it may be one nobody has
  // ridden: the rail would otherwise show a panel whose tab is gone.
  it("falls back to the profile when the open route loses its rides", () => {
    const { rerender } = renderDock({ rides: riddenOn(riddenRides, route) });
    fireEvent.click(screen.getByRole("tab", { name: /Rides/ }));
    expect(screen.getByRole("list", { name: "Ride history" })).toBeInTheDocument();

    rerender(
      <MemoryRouter>
        <RouteDock {...dockProps({ rides: [] })} />
      </MemoryRouter>,
    );

    expect(screen.queryByRole("list", { name: "Ride history" })).toBeNull();
    expect(screen.getByRole("tab", { name: /Profile/ })).toHaveAttribute("aria-selected", "true");
  });
});

describe("RouteDock on a phone", () => {
  beforeEach(() => {
    narrowViewport.value = true;
  });
  afterEach(() => {
    narrowViewport.value = false;
  });

  it("gives the climbs a stop of their own instead of a column over the chart", () => {
    renderDock({ rides: riddenOn(riddenRides, route) });

    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
      "Profile",
      "Climbs",
      "Forecast",
      "Rides",
    ]);
    expect(screen.getByRole("img", { name: /^Elevation profile of / })).toBeInTheDocument();
    expect(screen.queryByText("Ascent")).toBeNull();
    expect(screen.queryByRole("button", { name: /climbs?$/ })).toBeNull();
  });

  it("opens a climb on the profile", () => {
    const onSelectClimb = vi.fn();
    renderDock({ onSelectClimb });

    fireEvent.click(screen.getByRole("tab", { name: "Climbs" }));
    const list = within(screen.getByRole("tabpanel")).getAllByRole("button");
    expect(list).toHaveLength(climbs.length);
    fireEvent.click(list[0] as HTMLElement);

    expect(onSelectClimb).toHaveBeenCalledExactlyOnceWith(climbs[0]);
    expect(screen.getByRole("tab", { name: "Profile" })).toHaveAttribute("aria-selected", "true");
  });

  it("has no climbs stop for a route without climbs", () => {
    renderDock({ climbs: [] });

    expect(screen.queryByRole("tab", { name: "Climbs" })).toBeNull();
  });

  it("stays open in the drawer however a wide screen left it", () => {
    renderDock({ open: false });

    expect(screen.getByRole("tab", { name: "Profile" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Hide the route detail" })).toBeNull();
  });
});
