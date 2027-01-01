import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { regionBordersQuery, routeGeometryQuery, settingsQuery } from "../../api/queries";
import { ApiError } from "../../api/request";
import { haversineMetres } from "../../lib/profile";
import { seedQuery } from "../../test/seedQuery";

const preview = vi.hoisted(() => vi.fn());
const create = vi.hoisted(() => vi.fn());
const replace = vi.hoisted(() => vi.fn());
const remove = vi.hoisted(() => vi.fn());
const openedPlan = vi.hoisted(() => ({ value: {} }));
const mapPoint = vi.hoisted(() => ({ value: { longitude: 8, latitude: 49 } }));
const narrowViewport = vi.hoisted(() => ({ value: false }));
const routeOverlay = vi.hoisted(() => vi.fn());
const camera = vi.hoisted(() => ({
  easeTo: vi.fn(),
  fitBounds: vi.fn(),
  resize: vi.fn(),
  getContainer: () => ({ clientWidth: 800, clientHeight: 600 }),
}));
// Keyed by "longitude,latitude" as last rendered, so a test can drive a
// marker's drag without a real pointer gesture on a mocked map.
const markerDragHandlers = vi.hoisted(
  () => new Map<string, (event: { lngLat: { lng: number; lat: number } }) => void>(),
);
const markerMoveHandlers = vi.hoisted(
  () => new Map<string, (event: { lngLat: { lng: number; lat: number } }) => void>(),
);
// Answers every waypoint unmoved unless a test says otherwise.
const searchPicks = vi.hoisted(() => ({
  value: [] as Array<{ name: string; longitude: number; latitude: number }>,
}));
const snap = vi.hoisted(() =>
  vi.fn(async (at: { longitude: number; latitude: number }) => ({
    data: { ...at, snapped: false },
  })),
);

vi.mock("../../api/generated", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/generated")>()),
  getGetPlanQueryKey: (id: number) => ["plan", id],
  useCreatePlan: () => ({ isPending: false, mutateAsync: create }),
  useGetPlan: () => openedPlan.value,
  useDeletePlan: () => ({ isPending: false, mutateAsync: remove }),
  usePreviewPlanRoute: () => ({ mutate: preview }),
  useReplacePlan: () => ({ isPending: false, mutateAsync: replace }),
  snapPlace: snap,
  // Rows ask for their names once a geocoder is configured; none is known here.
  getReversePlaceQueryOptions: (
    params: unknown,
    options: { query: { select: (response: unknown) => string } },
  ) => ({
    queryKey: ["place", params],
    queryFn: async () => ({ data: {} }),
    select: options.query.select,
  }),
}));
vi.mock("../../api/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/queries")>()),
  webUIConfigQuery: () => ({ queryKey: ["config"], queryFn: vi.fn() }),
}));
vi.mock("../../components/Layout", () => ({
  PageShell: ({ children }: { children: React.ReactNode }) => <main>{children}</main>,
  Layout: ({
    map,
    children,
    dock,
    workspaceLabel,
    workspace = "overlay",
  }: {
    map: React.ReactNode;
    children: React.ReactNode;
    dock: React.ReactNode;
    workspaceLabel: string;
    workspace?: "overlay" | "sidebar";
  }) => (
    <main>
      {workspace === "sidebar" ? <aside aria-label={workspaceLabel}>{children}</aside> : null}
      {map}
      <div className="shell__overlay">
        {workspace === "sidebar" ? null : <aside aria-label={workspaceLabel}>{children}</aside>}
        {workspace === "sidebar" ? null : dock}
      </div>
      {workspace === "sidebar" ? dock : null}
    </main>
  ),
}));
vi.mock("../../lib/mediaQuery", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/mediaQuery")>()),
  useNarrowViewport: () => narrowViewport.value,
}));
vi.mock("../../components/map/MapWidget", () => ({
  MapWidget: ({
    children,
    furniture,
    onClick,
    onMouseDown,
    onMoveStart,
  }: {
    children: React.ReactNode;
    furniture?: React.ReactNode;
    onClick?: (event: {
      lngLat: { lng: number; lat: number };
      originalEvent: { altKey: boolean; target: EventTarget | null };
    }) => void;
    onMouseDown?: (event: {
      lngLat: { lng: number; lat: number };
      originalEvent: { altKey: boolean; button: number; target: EventTarget | null };
    }) => void;
    onMoveStart?: (event: { originalEvent?: Event }) => void;
  }) => (
    <>
      <button
        type="button"
        aria-label="Plan route map"
        onMouseDown={(event) =>
          onMouseDown?.({
            lngLat: { lng: mapPoint.value.longitude, lat: mapPoint.value.latitude },
            originalEvent: { altKey: event.altKey, button: event.button, target: event.target },
          })
        }
        onClick={(event) =>
          onClick?.({
            lngLat: { lng: mapPoint.value.longitude, lat: mapPoint.value.latitude },
            originalEvent: { altKey: event.altKey, target: event.target },
          })
        }
      >
        {children}
      </button>
      <button
        type="button"
        aria-label="Pan map"
        onClick={(event) => onMoveStart?.({ originalEvent: event.nativeEvent })}
      />
      <button type="button" aria-label="Resize map" onClick={() => onMoveStart?.({})} />
      {furniture}
    </>
  ),
}));
vi.mock("../../components/map/MapControls", () => ({
  MapControls: ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="plan-map-controls">{children}</div>
  ),
}));
vi.mock("../../components/map/BasemapPicker", () => ({
  BasemapPicker: () => <span data-testid="plan-basemap-picker" />,
}));
vi.mock("../../components/map/MapViewport", () => ({
  MapViewport: ({ bounds, fitRevision }: { bounds: unknown; fitRevision: number }) => (
    <output data-testid="plan-viewport" data-fit-revision={fitRevision}>
      {JSON.stringify(bounds)}
    </output>
  ),
}));
vi.mock("react-map-gl/maplibre", () => ({
  useMap: () => ({ current: camera }),
  Marker: ({
    children,
    longitude,
    latitude,
    onDrag,
    onDragEnd,
  }: {
    children: React.ReactNode;
    longitude: number;
    latitude: number;
    onDrag?: (event: { lngLat: { lng: number; lat: number } }) => void;
    onDragEnd?: (event: { lngLat: { lng: number; lat: number } }) => void;
  }) => {
    if (onDrag) {
      markerMoveHandlers.set(`${longitude},${latitude}`, onDrag);
    }
    if (onDragEnd) {
      markerDragHandlers.set(`${longitude},${latitude}`, onDragEnd);
    }
    return <div className="maplibregl-marker">{children}</div>;
  },
  Source: ({ id, data, children }: { id: string; data: unknown; children: React.ReactNode }) => (
    <div data-testid={id} data-geometry={JSON.stringify(data)}>
      {children}
    </div>
  ),
  Layer: ({ id, layout }: { id: string; layout?: { visibility?: string } }) => (
    <i data-testid={id} data-visibility={layout?.visibility ?? "visible"} />
  ),
  ScaleControl: ({ position, unit }: { position: string; unit: string }) => (
    <output data-testid="plan-scale" data-position={position} data-unit={unit} />
  ),
}));
vi.mock("../routes/RouteOverlay", () => ({
  RouteOverlay: ({
    coordinates,
    showTerminals,
    surface,
  }: {
    coordinates: unknown[];
    showTerminals?: boolean;
    surface?: unknown;
  }) => {
    routeOverlay({ coordinates, showTerminals, surface });
    return <output data-testid="route-line">{coordinates.length}</output>;
  },
}));
vi.mock("../routes/ElevationProfile", () => ({
  ElevationProfile: () => <div>elevation profile</div>,
}));
// Covered on its own in PlaceSearch.test.tsx; here it only hands over what was picked.
vi.mock("./PlaceSearch", () => ({
  PlaceSearch: ({ onAdd }: { onAdd: (places: typeof searchPicks.value) => void }) => (
    <button type="button" onClick={() => onAdd(searchPicks.value)}>
      Search places
    </button>
  ),
}));
// Covered on its own in PlanDelivery.test.tsx; this suite only needs to know
// whether the header renders it, not the delivery query behind it.
vi.mock("./PlanDelivery", () => ({
  PlanDeliveryTrigger: ({ planId }: { planId: number | null }) =>
    planId === null ? null : <span data-testid="plan-delivery-trigger" />,
}));

const { PlanPage } = await import("./PlanPage");

// A router that knows no roads: every leg is the straight line between its waypoints.
function straightRouter(
  variables: { data: { waypoints: { longitude: number; latitude: number }[] } },
  callbacks: { onSuccess: (value: unknown) => void },
) {
  const coordinates = variables.data.waypoints.map(({ longitude, latitude }) => [
    longitude,
    latitude,
  ]);
  let distance = 0;
  const waypointProgress = coordinates.map((position, index) => {
    const previous = coordinates[index - 1];
    distance += previous
      ? haversineMetres(previous as [number, number], position as [number, number])
      : 0;
    return { distanceMetres: distance };
  });
  callbacks.onSuccess({
    data: {
      geometry: { type: "LineString", coordinates },
      distanceMetres: distance,
      ascentMetres: 0,
      waypointProgress,
    },
  });
}

// An L-shaped library route copied with only its ends: tracing has to find the corner.
const cornerCopy = {
  pathname: "/plan",
  state: {
    name: "Corner",
    profile: "trekking",
    waypoints: [
      { longitude: 8, latitude: 49 },
      { longitude: 8.04, latitude: 49.04 },
    ],
    trace: {
      route: [
        ...Array.from({ length: 40 }, (_, index) => [8 + index / 1000, 49]),
        ...Array.from({ length: 41 }, (_, index) => [8.04, 49 + index / 1000]),
      ],
      indices: [0, 80],
    },
  },
};

/** A region the service holds no border for, and so answers none. */
const BORDERLESS = "europe/atlantis";

/** Longitude 7.5 to 8.5 and latitude 48.5 to 49.5, whatever region it stands for. */
function squareRegion(region: string) {
  const ring = [
    [7.5, 48.5],
    [8.5, 48.5],
    [8.5, 49.5],
    [7.5, 49.5],
    [7.5, 48.5],
  ];
  return { region, polygons: [[ring]] };
}

function renderPage(
  path: string | { pathname: string; state: unknown } = "/plan",
  config: { placeNames?: boolean } = {},
  regions: string[] = [],
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, ["config"], {
    basemaps: [
      { name: "Streets", styleUrl: "https://tiles.example/style.json", darkCartography: false },
    ],
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "admin@example.test", admin: true },
    planning: true,
    ...config,
  });
  seedQuery(client, settingsQuery().queryKey, { surface: { regions } });
  seedQuery(client, regionBordersQuery(regions).queryKey, {
    borders: regions.filter((region) => region !== BORDERLESS).map(squareRegion),
  });

  return Object.assign(
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path="/plan" element={<PlanPage />} />
            <Route path="/plan/:planId" element={<PlanPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
    { client },
  );
}

beforeEach(() => {
  vi.useFakeTimers();
  preview.mockReset();
  create.mockReset();
  replace.mockReset();
  remove.mockReset();
  routeOverlay.mockReset();
  camera.easeTo.mockReset();
  camera.fitBounds.mockReset();
  openedPlan.value = {};
  mapPoint.value = { longitude: 8, latitude: 49 };
  markerDragHandlers.clear();
  markerMoveHandlers.clear();
});

afterEach(() => vi.useRealTimers());

/** The waypoint rows as they read, newest markup: one line per stop. */
function waypointRows(): string[] {
  return within(screen.getByRole("list", { name: "Waypoints" }))
    .getAllByRole("listitem")
    .map((row) => row.textContent?.replace(/\s+/g, " ").trim() ?? "");
}

/** The coordinate a row shows, which is what an ungeocoded waypoint reads as. */
function firstWaypointCoordinates(): string {
  return waypointRows()[0] ?? "";
}

describe("edgeSpeed", () => {
  it("scrolls up near the top, down near the bottom, and not in between", async () => {
    const { edgeSpeed } = await import("./PlannerSidebar");

    expect(edgeSpeed(100, 500, 300)).toBe(0);
    expect(edgeSpeed(100, 500, 110)).toBeLessThan(0);
    expect(edgeSpeed(100, 500, 490)).toBeGreaterThan(0);
    // Hardest at the very edge, gentler a row in.
    expect(edgeSpeed(100, 500, 100)).toBeLessThan(edgeSpeed(100, 500, 130));
    expect(edgeSpeed(100, 500, 500)).toBeGreaterThan(edgeSpeed(100, 500, 470));
  });
});

describe("PlanPage", () => {
  it("shows the delivery trigger only once a plan is saved", async () => {
    vi.useRealTimers();
    renderPage();
    expect(screen.queryByTestId("plan-delivery-trigger")).toBeNull();

    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1 },
          ],
          geometry: {
            type: "LineString",
            coordinates: [
              [8, 49],
              [8.1, 49.1],
            ],
          },
          distanceMetres: 10_000,
          ascentMetres: 100,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage("/plan/4");
    await act(async () => {});
    expect(screen.getByTestId("plan-delivery-trigger")).toBeInTheDocument();
  });

  it("links a published plan back to its route page until it is edited", async () => {
    vi.useRealTimers();
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: true,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1 },
          ],
          geometry: {
            type: "LineString",
            coordinates: [
              [8, 49],
              [8.1, 49.1],
            ],
          },
          distanceMetres: 10_000,
          ascentMetres: 100,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage("/plan/4");
    await act(async () => {});
    expect(screen.getByRole("link", { name: "View the route" })).toHaveAttribute(
      "href",
      "/routes/local/4/1",
    );

    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
    expect(screen.queryByRole("link", { name: "View the route" })).toBeNull();
    expect(screen.getByRole("button", { name: "View the route" })).toBeDisabled();
  });

  it("renders the planner with a mocked map and labels drafts", async () => {
    vi.useRealTimers();
    renderPage();

    expect(screen.getByRole("button", { name: "Plan route map" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Plans" }));
    expect(await screen.findByRole("menuitem", { name: "New plan" })).toHaveAttribute(
      "href",
      "/plan",
    );
    // An unsaved plan has nothing to delete.
    expect(screen.queryByRole("menuitem", { name: /Delete this plan/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Draft" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("plan-map-controls")).toBeInTheDocument();
    expect(screen.getByTestId("plan-basemap-picker")).toBeInTheDocument();
    expect(screen.getByTestId("plan-scale")).toHaveAttribute("data-position", "bottom-left");
    expect(screen.getByTestId("plan-scale")).toHaveAttribute("data-unit", "metric");
  });

  it("traces a copied route round by round, keeping only the ones routing needs", async () => {
    preview.mockImplementation(straightRouter);
    renderPage(cornerCopy);
    await act(async () => {});
    expect(
      screen.getByText("Tracing the copied route with 2 waypoints…").closest('[role="status"]'),
    ).not.toBeNull();
    expect(screen.getByText("2 wp")).toBeInTheDocument();

    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }

    expect(screen.queryByText(/Tracing the copied route/)).not.toBeInTheDocument();
    expect(waypointRows()).toHaveLength(3);
    expect(waypointRows()[1]).toContain("49.0000, 8.0400");
    expect(preview).toHaveBeenCalledTimes(4);
    expect(create).not.toHaveBeenCalled();
  });

  it("summarises a copy once it traces cleanly, hiding the chip after 10 s unless it is hovered", async () => {
    preview.mockImplementation(straightRouter);
    renderPage(cornerCopy);
    await act(async () => {});

    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }

    expect(screen.getByText("3 wp")).toBeInTheDocument();
    expect(screen.getByText("2 → 3 → 3")).toBeInTheDocument();
    expect(screen.getByText("Followed")).toBeInTheDocument();

    const chip = screen.getByText(/Tracing finished with/).closest('[role="status"]')?.parentElement
      ?.parentElement as HTMLElement;
    fireEvent.mouseEnter(chip);
    act(() => vi.advanceTimersByTime(15_000));
    expect(screen.getByText("3 wp")).toBeInTheDocument();

    fireEvent.mouseLeave(chip);
    act(() => vi.advanceTimersByTime(11_000));
    expect(screen.queryByText("3 wp")).not.toBeInTheDocument();
  });

  it("dismisses the finished summary at once, and shows none after Cancel", async () => {
    preview.mockImplementation(straightRouter);
    const first = renderPage(cornerCopy);
    await act(async () => {});
    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("3 wp")).not.toBeInTheDocument();
    first.unmount();

    renderPage(cornerCopy);
    await act(async () => {});
    act(() => vi.runOnlyPendingTimers());
    fireEvent.click(screen.getByRole("button", { name: "Cancel tracing" }));
    act(() => vi.runOnlyPendingTimers());
    act(() => vi.runOnlyPendingTimers());
    expect(screen.queryByText(/Tracing/)).not.toBeInTheDocument();
  });

  it("locks editing while a copy is traced, until it is paused", async () => {
    preview.mockImplementation(straightRouter);
    renderPage(cornerCopy);
    await act(async () => {});
    const map = screen.getByRole("button", { name: "Plan route map" });

    expect(screen.getByLabelText("Plan name")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Reverse" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Avoid an area" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Show the copied route" })).toBeEnabled();
    mapPoint.value = { longitude: 8.02, latitude: 49.02 };
    fireEvent.click(map);
    expect(waypointRows()).toHaveLength(2);

    fireEvent.click(screen.getByRole("button", { name: "Pause tracing" }));
    expect(screen.getByText("Tracing paused with 2 waypoints.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reverse" })).toBeEnabled();
    act(() => vi.runOnlyPendingTimers());
    act(() => vi.runOnlyPendingTimers());
    expect(waypointRows()).toHaveLength(2);

    fireEvent.click(screen.getByRole("button", { name: "Resume tracing" }));
    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }
    expect(screen.queryByText(/Tracing the copied route/)).not.toBeInTheDocument();
    expect(waypointRows()).toHaveLength(3);
  });

  it("reports a finished trace's time without its pauses, and every routing round it made", async () => {
    preview.mockImplementation(straightRouter);
    const started = Date.now();
    renderPage(cornerCopy);
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: "Pause tracing" }));
    act(() => vi.advanceTimersByTime(60_000));
    fireEvent.click(screen.getByRole("button", { name: "Resume tracing" }));
    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }

    const summary = screen.getByText("Waypoints").closest("dl") as HTMLElement;
    const stat = (term: string) => within(summary).getByText(term).nextElementSibling?.textContent;
    const unpaused = Math.round((Date.now() - started - 60_000) / 1000);
    expect(Math.abs(Number.parseInt(stat("Time") ?? "", 10) - unpaused)).toBeLessThanOrEqual(1);
    expect(stat("Rounds")).toBe(String(preview.mock.calls.length));
  });

  it("ends a trace on cancel, or on an edit made while it is paused", async () => {
    preview.mockImplementation(straightRouter);
    const first = renderPage(cornerCopy);
    await act(async () => {});
    // The first preview lands and queues a round: cancelling must drop it too.
    act(() => vi.runOnlyPendingTimers());
    fireEvent.click(screen.getByRole("button", { name: "Cancel tracing" }));
    act(() => vi.runOnlyPendingTimers());
    act(() => vi.runOnlyPendingTimers());
    expect(screen.queryByText(/Tracing/)).not.toBeInTheDocument();
    expect(waypointRows()).toHaveLength(2);
    expect(preview).toHaveBeenCalledTimes(1);
    first.unmount();

    const unchanged = renderPage(cornerCopy);
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: "Pause tracing" }));
    fireEvent.click(screen.getByRole("button", { name: "Route type" }));
    act(() => vi.advanceTimersByTime(0));
    fireEvent.click(screen.getByRole("menuitem", { name: "Trekking" }));
    expect(screen.getByText("Tracing paused with 2 waypoints.")).toBeInTheDocument();
    unchanged.unmount();

    const renamed = renderPage(cornerCopy);
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: "Pause tracing" }));
    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Corner loop" } });
    expect(screen.queryByText(/Tracing/)).not.toBeInTheDocument();
    act(() => vi.runOnlyPendingTimers());
    act(() => vi.runOnlyPendingTimers());
    expect(waypointRows()).toHaveLength(2);
    renamed.unmount();

    renderPage(cornerCopy);
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: "Pause tracing" }));
    mapPoint.value = { longitude: 8.02, latitude: 49.02 };
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.runOnlyPendingTimers());
    expect(screen.queryByText(/Tracing/)).not.toBeInTheDocument();
    expect(waypointRows()).toHaveLength(3);
  });

  it("says so when the waypoint cap stops a trace short of the copied route", async () => {
    preview.mockImplementation(straightRouter);
    // A zigzag whose teeth sit about 110 m off every leg: following it needs more than the cap.
    const route = Array.from({ length: 401 }, (_, index) => [
      8 + index / 1000,
      49 + (index % 2) / 1000,
    ]);
    const indices = Array.from({ length: 200 }, (_, index) => index * 2);
    renderPage({
      pathname: "/plan",
      state: {
        name: "Zigzag",
        profile: "trekking",
        waypoints: indices.map((index) => ({
          longitude: route[index]?.[0],
          latitude: route[index]?.[1],
        })),
        trace: { route, indices },
      },
    });
    await act(async () => {});

    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }

    expect(screen.queryByText(/Tracing the copied route/)).not.toBeInTheDocument();
    expect(screen.getByText("Stopped short · 200 wp")).toBeInTheDocument();
    expect(screen.getByText(/Tracing stopped before the plan fully follows/)).toBeInTheDocument();
    // Unlike a normal finish, a stopped-short chip never hides itself.
    act(() => vi.advanceTimersByTime(15_000));
    expect(screen.getByText("Stopped short · 200 wp")).toBeInTheDocument();
    // The strayed stretches show once the line has morphed into its routed shape.
    act(() => vi.advanceTimersByTime(500));
    const strayed = () =>
      JSON.parse(screen.getByTestId("plan-copied-route-deviations").dataset.geometry ?? "{}")
        .geometry.coordinates;
    expect(strayed().length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "Show the copied route" }));
    expect(screen.queryByTestId("plan-copied-route-deviations")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show the copied route" }));
    expect(strayed().length).toBeGreaterThan(0);

    // A preview that fails leaves the old line on screen, so its strayed stretches go.
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
        callbacks.onError(new Error("unavailable")),
    );
    fireEvent.click(screen.getByRole("button", { name: "Route type" }));
    act(() => vi.advanceTimersByTime(0));
    fireEvent.click(screen.getByRole("menuitem", { name: "Gravel" }));
    // Only an edit to the route clears it: the figures no longer describe the plan.
    expect(screen.queryByText(/Tracing stopped before/)).not.toBeInTheDocument();
    act(() => vi.advanceTimersByTime(300));
    expect(screen.queryByTestId("plan-copied-route-deviations")).not.toBeInTheDocument();
  });

  it("pauses tracing while the routing engine is busy and resumes where it stopped", async () => {
    preview.mockImplementationOnce(
      (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
        callbacks.onError(
          new ApiError(502, "routing_busy", "the routing engine is busy; try again in a moment"),
        ),
    );
    preview.mockImplementation(straightRouter);
    renderPage(cornerCopy);
    await act(async () => {});

    act(() => vi.advanceTimersByTime(300));
    expect(screen.getByText(/Tracing paused: the routing engine is busy/)).toBeInTheDocument();
    expect(screen.queryByText("Preview unavailable")).not.toBeInTheDocument();
    act(() => vi.advanceTimersByTime(5000));
    expect(preview).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Resume tracing" }));
    for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
      act(() => vi.runOnlyPendingTimers());
    }

    expect(screen.queryByText(/Tracing the copied route/)).not.toBeInTheDocument();
    expect(waypointRows()).toHaveLength(3);
  });

  describe("while the routing engine is busy", () => {
    const twoPoints = {
      pathname: "/plan",
      state: {
        name: "Leg",
        profile: "trekking",
        waypoints: [
          { longitude: 8, latitude: 49 },
          { longitude: 8.04, latitude: 49.04 },
        ],
      },
    };
    const turnAway = (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
      callbacks.onError(new ApiError(502, "routing_busy", "the routing engine is busy"));

    it("asks again twice with growing waits, then leaves it to the admin", async () => {
      preview.mockImplementation(turnAway);
      renderPage(twoPoints);
      await act(async () => {});

      act(() => vi.advanceTimersByTime(300));
      expect(preview).toHaveBeenCalledTimes(1);
      expect(screen.getByText("Routing engine busy")).toBeInTheDocument();
      expect(screen.queryByText("Preview unavailable")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();

      act(() => vi.advanceTimersByTime(3_999));
      expect(preview).toHaveBeenCalledTimes(1);
      act(() => vi.advanceTimersByTime(1));
      expect(preview).toHaveBeenCalledTimes(2);
      act(() => vi.advanceTimersByTime(11_999));
      expect(preview).toHaveBeenCalledTimes(2);
      act(() => vi.advanceTimersByTime(1));
      expect(preview).toHaveBeenCalledTimes(3);
      act(() => vi.advanceTimersByTime(600_000));
      expect(preview).toHaveBeenCalledTimes(3);

      preview.mockImplementation(straightRouter);
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      act(() => vi.advanceTimersByTime(300));
      expect(preview).toHaveBeenCalledTimes(4);
      expect(screen.queryByText("Routing engine busy")).not.toBeInTheDocument();
    });

    it("drops the retry once the plan is edited", async () => {
      preview.mockImplementationOnce(turnAway);
      preview.mockImplementation(straightRouter);
      renderPage(twoPoints);
      await act(async () => {});
      act(() => vi.advanceTimersByTime(300));
      expect(screen.getByText("Routing engine busy")).toBeInTheDocument();

      mapPoint.value = { longitude: 8.1, latitude: 49.1 };
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      await act(async () => {});
      expect(screen.queryByText("Routing engine busy")).not.toBeInTheDocument();
      act(() => vi.advanceTimersByTime(600_000));

      expect(preview).toHaveBeenCalledTimes(2);
      expect(preview.mock.calls[1]?.[0].data.waypoints).toHaveLength(3);
    });

    it("greys out the old figures, and leaves saying why to the busy bar", async () => {
      preview.mockImplementationOnce(straightRouter);
      preview.mockImplementation(turnAway);
      renderPage(twoPoints);
      await act(async () => {});
      act(() => vi.advanceTimersByTime(300));

      fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
      act(() => vi.advanceTimersByTime(1_000));

      expect(screen.getByText("Routing engine busy")).toBeInTheDocument();
      expect(screen.queryByText(/Calculating/)).not.toBeInTheDocument();
      expect(screen.getByLabelText("Planned route summary").parentElement).toHaveClass(
        "opacity-40",
      );
    });

    it("does not ask again for waypoints that cannot be routed", async () => {
      preview.mockImplementation(
        (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
          callbacks.onError(new ApiError(502, "routing_failed", "could not route")),
      );
      renderPage(twoPoints);
      await act(async () => {});
      act(() => vi.advanceTimersByTime(600_000));

      expect(preview).toHaveBeenCalledTimes(1);
      expect(screen.getByText("Preview unavailable")).toBeInTheDocument();
    });
  });

  describe("while a route is being recalculated", () => {
    const answers: Array<() => void> = [];
    /** A router that answers only when told to, with a route `metres` long. */
    const slowRouter = (metres: () => number) => (variables: unknown, callbacks: unknown) => {
      answers.push(() =>
        straightRouter(variables as Parameters<typeof straightRouter>[0], {
          onSuccess: (value) => {
            const { data } = value as { data: { geometry: { coordinates: number[][] } } };
            // A longer route bends once more, so its line differs too.
            const detour = metres() === 10_000 ? [] : [[8.1, 49.2]];
            const coordinates = [...data.geometry.coordinates, ...detour];
            (callbacks as Parameters<typeof straightRouter>[1]).onSuccess({
              data: {
                ...data,
                geometry: { ...data.geometry, coordinates },
                distanceMetres: metres(),
              },
            });
          },
        }),
      );
    };
    const answer = () => act(() => answers.splice(0).forEach((send) => void send()));
    const figures = () => screen.getByLabelText("Planned route summary").parentElement;
    const chooseGravel = () => {
      fireEvent.click(screen.getByRole("button", { name: "Route type" }));
      act(() => vi.advanceTimersByTime(0));
      fireEvent.click(screen.getByRole("menuitem", { name: "Gravel" }));
    };
    let metres = 10_000;
    const drawRoute = () => {
      answers.length = 0;
      metres = 10_000;
      preview.mockImplementation(slowRouter(() => metres));
      renderPage();
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      mapPoint.value = { longitude: 8.1, latitude: 49.1 };
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      act(() => vi.advanceTimersByTime(300));
      answer();
    };

    it("says so after a profile switch, greys out the old figures, then tells what changed", () => {
      drawRoute();
      expect(screen.getByText("Trekking route updated")).toBeInTheDocument();
      act(() => vi.advanceTimersByTime(4_000));
      expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();

      chooseGravel();
      act(() => vi.advanceTimersByTime(499));
      expect(screen.queryByText(/Calculating/)).not.toBeInTheDocument();
      expect(figures()).not.toHaveClass("opacity-40");
      act(() => vi.advanceTimersByTime(1));
      expect(screen.getByText("Calculating gravel route…")).toBeInTheDocument();
      expect(figures()).toHaveClass("opacity-40");

      metres = 11_500;
      answer();
      expect(screen.getByText("Gravel route updated")).toBeInTheDocument();
      expect(screen.getByText(/1\.5 km longer/)).toBeInTheDocument();
      expect(figures()).not.toHaveClass("opacity-40");
    });

    it("confirms an answer that changed nothing, and never shows a spinner for a fast one", () => {
      drawRoute();
      act(() => vi.advanceTimersByTime(4_000));

      chooseGravel();
      act(() => vi.advanceTimersByTime(350));
      answer();
      expect(screen.queryByText(/Calculating/)).not.toBeInTheDocument();
      expect(screen.getByText(/same as before/)).toBeInTheDocument();
      act(() => vi.advanceTimersByTime(4_000));
      expect(screen.queryByText(/Gravel route/)).not.toBeInTheDocument();
    });

    it("takes the old message away at once, but never flashes a spinner between fast answers", () => {
      drawRoute();
      for (let edit = 0; edit < 3; edit++) {
        act(() => vi.advanceTimersByTime(1_000));
        expect(screen.getByText("Trekking route updated")).toBeInTheDocument();
        fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
        expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();
        act(() => vi.advanceTimersByTime(450));
        expect(screen.queryByText(/Calculating/)).not.toBeInTheDocument();
        expect(figures()).not.toHaveClass("opacity-40");
        answer();
      }
    });

    it("replaces the alert of a failed preview once the plan is edited again", () => {
      drawRoute();
      preview.mockImplementationOnce(
        (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
          callbacks.onError(new ApiError(502, "routing_failed", "could not route")),
      );
      fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
      act(() => vi.advanceTimersByTime(600));
      expect(screen.getByText("Preview unavailable")).toBeInTheDocument();

      fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
      act(() => vi.advanceTimersByTime(500));
      expect(screen.queryByText("Preview unavailable")).not.toBeInTheDocument();
      expect(screen.getByText("Calculating trekking route…")).toBeInTheDocument();
      answer();
      expect(screen.getByText("Trekking route updated")).toBeInTheDocument();
    });

    it("clears a finished trace's summary out of the bar's way once the route is edited", async () => {
      preview.mockImplementation(straightRouter);
      renderPage(cornerCopy);
      await act(async () => {});
      for (let step = 0; step < 20 && screen.queryByText(/Tracing the copied route/); step++) {
        act(() => vi.runOnlyPendingTimers());
      }
      fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
      expect(screen.getByText("3 wp")).toBeInTheDocument();

      fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
      expect(screen.queryByText("3 wp")).not.toBeInTheDocument();
    });

    it("keeps quiet about an opened plan whose route comes back as stored", async () => {
      answers.length = 0;
      preview.mockImplementation(slowRouter(() => 10_000));
      openedPlan.value = {
        isPending: false,
        isError: false,
        data: {
          data: {
            id: 7,
            version: 1,
            name: "Stored",
            profile: "trekking",
            cues: false,
            published: false,
            waypoints: [
              { longitude: 8, latitude: 49 },
              { longitude: 8.1, latitude: 49.1 },
            ],
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49],
                [8.1, 49.1],
              ],
            },
            distanceMetres: 10_000,
            ascentMetres: 0,
          },
        },
      };
      renderPage("/plan/7");
      await act(async () => {});
      act(() => vi.advanceTimersByTime(300));
      expect(answers).toHaveLength(1);
      answer();
      expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();

      // Neither a new name nor turn cues calculate anything.
      fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
      expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: /Turn cues/ }));
      act(() => vi.advanceTimersByTime(300));
      expect(answers).toHaveLength(0);
      expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();
    });
  });

  it("stops tracing a copied route when the routing engine refuses, keeping its waypoints", async () => {
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
        callbacks.onError(new Error("unavailable")),
    );
    renderPage({
      pathname: "/plan",
      state: {
        name: "Corner",
        profile: "trekking",
        waypoints: [
          { longitude: 8, latitude: 49 },
          { longitude: 8.04, latitude: 49.04 },
        ],
        trace: {
          route: [
            [8, 49],
            [8.04, 49],
            [8.04, 49.04],
          ],
          indices: [0, 2],
        },
      },
    });
    await act(async () => {});
    expect(screen.getByText("Tracing the copied route with 2 waypoints…")).toBeInTheDocument();

    act(() => vi.advanceTimersByTime(300));

    expect(screen.queryByText(/Tracing the copied route/)).not.toBeInTheDocument();
    expect(screen.getByText("Preview unavailable")).toBeInTheDocument();
    expect(waypointRows()).toHaveLength(2);
    expect(screen.queryByText(/Tracing finished|Stopped short/)).not.toBeInTheDocument();

    // The copied route stays on the map to compare against, until it is toggled off.
    const toggle = screen.getByRole("button", { name: "Show the copied route" });
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(
      JSON.parse(screen.getByTestId("plan-copied-route").dataset.geometry ?? "{}").geometry
        .coordinates,
    ).toHaveLength(3);
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    // Hidden, not removed: a layer mounted again later would draw over the plan.
    expect(screen.getByTestId("plan-copied-route-line")).toHaveAttribute("data-visibility", "none");
  });

  it("initializes a new draft from a copied route seed without saving it", async () => {
    preview.mockImplementation(
      (
        _variables: unknown,
        callbacks: {
          onSuccess: (value: {
            data: {
              geometry: { type: "LineString"; coordinates: number[][] };
              distanceMetres: number;
              ascentMetres: number;
            };
          }) => void;
        },
      ) =>
        callbacks.onSuccess({
          data: {
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49, 100],
                [8.1, 49.1, 200],
              ],
            },
            distanceMetres: 10_000,
            ascentMetres: 100,
          },
        }),
    );
    renderPage({
      pathname: "/plan",
      state: {
        name: "Alpine loop — Descent",
        profile: "trekking",
        waypoints: [
          { longitude: 8, latitude: 49 },
          { longitude: 8.1, latitude: 49.1 },
        ],
      },
    });
    await act(async () => {});

    expect(screen.getByLabelText("Plan name")).toHaveValue("Alpine loop — Descent");
    expect(waypointRows()[0]).toContain("49.0000, 8.0000");
    expect(waypointRows()[1]).toContain("49.1000, 8.1000");
    expect(screen.getByTestId("plan-viewport")).toHaveTextContent("[8,49,8.1,49.1]");
    expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "1");
    expect(screen.queryByRole("button", { name: "Show the copied route" })).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();

    act(() => vi.advanceTimersByTime(300));
    expect(screen.getByText("elevation profile")).toBeInTheDocument();
    expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "2");
  });

  it("frames a blank draft on the rider's own position", async () => {
    vi.stubGlobal("navigator", {
      geolocation: {
        getCurrentPosition: (
          found: (position: { coords: { latitude: number; longitude: number } }) => void,
        ) => found({ coords: { latitude: 49, longitude: 8 } }),
      },
    });
    try {
      renderPage();
      await act(async () => {});

      expect(screen.getByTestId("plan-viewport")).toHaveTextContent("[7.99,48.99,8.01,49.01]");
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));

      expect(screen.getByTestId("plan-viewport")).toHaveTextContent("null");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("folds and reopens the elevation panel", () => {
    renderPage();

    expect(screen.getByText("elevation profile")).toBeInTheDocument();
    expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "1");
    fireEvent.click(screen.getByRole("button", { name: "Hide the route detail" }));
    expect(screen.getByRole("button", { name: "Show the route detail" })).toBeInTheDocument();
    expect(screen.queryByText("elevation profile")).toBeNull();
    expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "0");
    fireEvent.click(screen.getByRole("button", { name: "Show the route detail" }));
    expect(screen.getByRole("button", { name: "Hide the route detail" })).toBeInTheDocument();
    expect(screen.getByText("elevation profile")).toBeInTheDocument();
    expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "1");
  });

  describe("the opening framing of a saved plan", () => {
    const viewport = () => screen.getByTestId("plan-viewport");
    const revision = () => viewport().getAttribute("data-fit-revision");
    const toggleStrip = () =>
      fireEvent.click(screen.getByRole("button", { name: /^(Hide|Show) the route detail$/ }));

    beforeEach(() => {
      preview.mockImplementation(straightRouter);
      openedPlan.value = {
        data: {
          data: {
            id: 4,
            name: "Stored line",
            profile: "trekking",
            cues: false,
            published: false,
            version: 2,
            waypoints: [
              { longitude: 8, latitude: 49 },
              { longitude: 8.1, latitude: 49.1 },
            ],
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49, 100],
                [8.1, 49.1, 200],
              ],
            },
            distanceMetres: 13_000,
            ascentMetres: 100,
            createdAt: "2026-09-15T09:00:00Z",
            updatedAt: "2026-09-15T09:00:00Z",
          },
        },
      };
      renderPage("/plan/4");
    });

    it("follows the strip while nothing has been moved, a rename or a resize included", () => {
      expect(viewport()).toHaveTextContent("[8,49,8.1,49.1]");
      expect(revision()).toBe("2");
      fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
      fireEvent.click(screen.getByRole("button", { name: "Resize map" }));

      toggleStrip();
      expect(revision()).toBe("0");
      toggleStrip();
      expect(revision()).toBe("2");
    });

    it("is not returned to by the strip once the map was panned", () => {
      fireEvent.click(screen.getByRole("button", { name: "Pan map" }));

      toggleStrip();
      expect(revision()).toBe("2");
    });

    it("is not returned to by the strip or a lost profile once the plan was edited", () => {
      fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
      toggleStrip();
      expect(revision()).toBe("2");
      toggleStrip();

      // Down to one waypoint and back up: the profile goes and a new one arrives.
      fireEvent.click(screen.getByRole("button", { name: "Delete waypoint 2" }));
      act(() => vi.runAllTimers());
      expect(revision()).toBe("2");
      mapPoint.value = { longitude: 8.2, latitude: 49.2 };
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      act(() => vi.runAllTimers());
      expect(revision()).toBe("2");
    });
  });

  it("does not re-frame for the elevation panel while it lives in the Drawer", () => {
    narrowViewport.value = true;
    try {
      renderPage();

      expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "0");
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      act(() => vi.advanceTimersByTime(300));
      expect(screen.getByTestId("plan-viewport")).toHaveAttribute("data-fit-revision", "0");
    } finally {
      narrowViewport.value = false;
    }
  });

  it("keeps history controls on the map beside the planner and dispatches their actions", () => {
    renderPage();
    const history = screen.getByRole("group", { name: "Planner history" });
    const undo = screen.getByRole("button", { name: "Undo" });
    const redo = screen.getByRole("button", { name: "Redo" });
    const reverse = screen.getByRole("button", { name: "Reverse" });

    expect(history).toHaveAttribute("data-orientation", "horizontal");
    expect(history.parentElement).toHaveClass("absolute");
    expect(document.querySelector(".shell__overlay")).not.toContainElement(
      screen.getByRole("complementary", { name: "Route planner controls" }),
    );
    expect(document.querySelector(".shell__overlay")).not.toContainElement(
      screen.getByRole("region", { name: "Planned route" }),
    );
    expect(
      screen.getByRole("complementary", { name: "Route planner controls" }),
    ).not.toContainElement(history);
    expect(undo).toBeDisabled();
    expect(redo).toBeDisabled();
    expect(reverse).toBeDisabled();
    expect(undo).toHaveAttribute("title", "Undo");
    expect(redo).toHaveAttribute("title", "Redo");
    expect(reverse).toHaveAttribute("title", "Reverse");

    const map = screen.getByRole("button", { name: "Plan route map" });
    fireEvent.click(map);
    mapPoint.value = { longitude: 8.1, latitude: 49.1 };
    fireEvent.click(map);
    expect(undo).toBeEnabled();
    expect(reverse).toBeEnabled();

    fireEvent.click(reverse);
    expect(firstWaypointCoordinates()).toContain("49.1000, 8.1000");
    fireEvent.click(undo);
    expect(firstWaypointCoordinates()).toContain("49.0000, 8.0000");
    fireEvent.click(redo);
    expect(firstWaypointCoordinates()).toContain("49.1000, 8.1000");
  });

  it("closes the loop with a copy of the start, undone in one step", () => {
    renderPage();
    const closeLoop = screen.getByRole("button", { name: "Close loop" });
    expect(closeLoop).toBeDisabled();
    expect(closeLoop).toHaveAttribute("title", "Close loop");

    const map = screen.getByRole("button", { name: "Plan route map" });
    fireEvent.click(map);
    expect(closeLoop).toBeDisabled();

    mapPoint.value = { longitude: 8.1, latitude: 49.1 };
    fireEvent.click(map);
    expect(closeLoop).toBeEnabled();

    fireEvent.click(closeLoop);
    expect(waypointRows()).toHaveLength(3);
    expect(waypointRows()[2]).toContain("49.0000, 8.0000");
    expect(closeLoop).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(waypointRows()).toHaveLength(2);
  });

  it("routes one preview after a burst and leaves the last good line up after a failure", () => {
    let failed = false;
    preview.mockImplementation(
      (
        _variables: unknown,
        callbacks: {
          onSuccess: (value: {
            data: {
              geometry: { type: "LineString"; coordinates: number[][] };
              distanceMetres: number;
              ascentMetres: number;
              waypointProgress: { distanceMetres: number }[];
            };
          }) => void;
          onError: (error: Error) => void;
        },
      ) => {
        if (failed) {
          callbacks.onError(new Error("Routing unavailable"));
        } else {
          callbacks.onSuccess({
            data: {
              geometry: {
                type: "LineString",
                coordinates: [
                  [8, 49],
                  [8.1, 49.1],
                ],
              },
              distanceMetres: 10_000,
              ascentMetres: 100,
              waypointProgress: [{ distanceMetres: 0 }, { distanceMetres: 13_400 }],
            },
          });
        }
      },
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(299));
    expect(preview).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    // The route shows once its legs have morphed out of their straight provisional lines.
    act(() => vi.advanceTimersByTime(500));

    expect(preview).toHaveBeenCalledOnce();
    expect(screen.getByTestId("route-line")).toHaveTextContent("2");
    expect(screen.getByTestId("plan-viewport")).toHaveTextContent("null");
    expect(routeOverlay).toHaveBeenCalledWith(expect.objectContaining({ showTerminals: false }));
    expect(routeOverlay).toHaveBeenLastCalledWith(expect.objectContaining({ surface: undefined }));
    expect(screen.getByLabelText("Planned route summary")).toHaveTextContent("10.0 km");
    expect(screen.getByLabelText("Planned route summary")).toHaveTextContent("100 m");
    failed = true;
    mapPoint.value = { longitude: 8.2, latitude: 49.2 };
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }), { altKey: true });
    act(() => vi.advanceTimersByTime(300));

    expect(screen.getByText("Routing unavailable")).toBeInTheDocument();
    // The routed leg keeps its shape; the unroutable one stays a straight provisional line.
    const drawn = JSON.parse(screen.getByTestId("plan-transition").dataset.geometry ?? "{}");
    expect(
      drawn.features.map((leg: { properties: { provisional: boolean } }) => leg.properties),
    ).toEqual([{ provisional: false }, { provisional: true }]);
  });

  it("passes classified preview ranges to the route overlay", () => {
    const ranges = [{ kind: "gravel" as const, startIndex: 0, endIndex: 1 }];
    preview.mockImplementation(
      (
        _variables: unknown,
        callbacks: {
          onSuccess: (value: {
            data: {
              geometry: { type: "LineString"; coordinates: number[][] };
              distanceMetres: number;
              ascentMetres: number;
              surface: { ranges: typeof ranges; matchedMetres: number };
            };
          }) => void;
        },
      ) =>
        callbacks.onSuccess({
          data: {
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49],
                [8.1, 49.1],
              ],
            },
            distanceMetres: 10_000,
            ascentMetres: 100,
            surface: { ranges, matchedMetres: 10_000 },
          },
        }),
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));
    // The route shows once its legs have morphed out of their straight provisional lines.
    act(() => vi.advanceTimersByTime(500));

    expect(routeOverlay).toHaveBeenLastCalledWith(expect.objectContaining({ surface: ranges }));
  });

  it("offers the ground stop only where the plan's surface was classified", () => {
    const ranges = [{ kind: "gravel" as const, startIndex: 0, endIndex: 1 }];
    const answer = (surface: { ranges: typeof ranges; matchedMetres: number } | undefined) =>
      preview.mockImplementation(
        (_variables: unknown, callbacks: { onSuccess: (value: unknown) => void }) =>
          callbacks.onSuccess({
            data: {
              geometry: {
                type: "LineString",
                coordinates: [
                  [8, 49, 100],
                  [8.1, 49.1, 140],
                ],
              },
              distanceMetres: 10_000,
              ascentMetres: 100,
              ...(surface === undefined ? {} : { surface }),
            },
          }),
      );

    answer(undefined);
    const { unmount } = renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));
    // One reading is not a choice, so the switcher stays away.
    expect(screen.queryByRole("tab", { name: "Ground" })).toBeNull();
    unmount();

    answer({ ranges, matchedMetres: 10_000 });
    const classified = renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));

    expect(screen.getByRole("tab", { name: "Profile" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Ground" }));
    // The ribbon labels the stretch and the table measures it.
    expect(screen.getAllByText("Gravel").length).toBeGreaterThan(1);
    classified.unmount();

    narrowViewport.value = true;
    try {
      renderPage();
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
      act(() => vi.advanceTimersByTime(300));

      // A phone shows both at once, with nothing to switch or fold.
      expect(screen.queryByRole("tab")).toBeNull();
      expect(screen.queryByRole("button", { name: "Hide the route detail" })).toBeNull();
      expect(screen.getAllByText("Gravel").length).toBeGreaterThan(1);
    } finally {
      narrowViewport.value = false;
    }
  });

  it("marks where the rider walks, on the strip and dashed over the route", () => {
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onSuccess: (value: unknown) => void }) =>
        callbacks.onSuccess({
          data: {
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49, 100],
                [8.001, 49, 100],
                [8.002, 49, 100],
                [8.003, 49, 100],
              ],
            },
            distanceMetres: 219,
            ascentMetres: 0,
            // The two middle vertices sit about 73 m and 146 m along.
            pushing: [{ startMetres: 73, endMetres: 145 }],
          },
        }),
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));
    // The route shows once its legs have morphed out of their straight provisional lines.
    act(() => vi.advanceTimersByTime(500));

    expect(screen.getByLabelText("Planned route summary")).toHaveTextContent("72 m");
    const walked = JSON.parse(
      screen.getByTestId("plan-pushing").getAttribute("data-geometry") ?? "{}",
    ) as { geometry: { coordinates: number[][][] } };
    // The middle third of the line, and only that.
    expect(walked.geometry.coordinates).toEqual([
      [
        [8.001, 49, 100],
        [8.002, 49, 100],
      ],
    ]);
  });

  it("draws no walked line on a route ridden throughout", () => {
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onSuccess: (value: unknown) => void }) =>
        callbacks.onSuccess({
          data: {
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49],
                [8.1, 49.1],
              ],
            },
            distanceMetres: 10_000,
            ascentMetres: 100,
          },
        }),
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));

    expect(screen.queryByTestId("plan-pushing")).toBeNull();
    expect(screen.queryByLabelText("Walked")).toBeNull();
  });

  it("leaves the route unpainted when the classification matched nothing", () => {
    preview.mockImplementation(
      (
        _variables: unknown,
        callbacks: {
          onSuccess: (value: {
            data: {
              geometry: { type: "LineString"; coordinates: number[][] };
              distanceMetres: number;
              ascentMetres: number;
              surface: { ranges: unknown[]; matchedMetres: number };
            };
          }) => void;
        },
      ) =>
        callbacks.onSuccess({
          data: {
            geometry: {
              type: "LineString",
              coordinates: [
                [8, 49],
                [8.1, 49.1],
              ],
            },
            distanceMetres: 10_000,
            ascentMetres: 100,
            surface: {
              ranges: [{ kind: "unknown", startIndex: 0, endIndex: 1 }],
              matchedMetres: 0,
            },
          },
        }),
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));
    // The route shows once its legs have morphed out of their straight provisional lines.
    act(() => vi.advanceTimersByTime(500));

    expect(routeOverlay).toHaveBeenLastCalledWith(expect.objectContaining({ surface: undefined }));
  });

  it("shows a save failure instead of leaving a rejected action behind", async () => {
    create.mockRejectedValue(new Error("Save unavailable"));
    renderPage();

    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Draft" } });
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await act(async () => {});
    expect(screen.getByRole("alert")).toHaveTextContent("Save unavailable");
  });

  it("starts a new draft after leaving an opened plan", async () => {
    const savedSurface = [{ kind: "asphalt" as const, startIndex: 0, endIndex: 1 }];
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1 },
          ],
          geometry: {
            type: "LineString",
            coordinates: [
              [8, 49],
              [8.1, 49.1],
            ],
          },
          distanceMetres: 10_000,
          ascentMetres: 100,
          surface: { ranges: savedSurface, matchedMetres: 10_000 },
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onError: (error: Error) => void }) =>
        callbacks.onError(new Error("Stored route could not refresh")),
    );
    renderPage({
      pathname: "/plan/4",
      state: {
        name: "Copied route",
        profile: "trekking",
        waypoints: [
          { longitude: 8.5, latitude: 49.5 },
          { longitude: 8.6, latitude: 49.6 },
        ],
      },
    });
    await act(async () => {});
    act(() => vi.advanceTimersByTime(300));

    expect(screen.getByDisplayValue("Stored loop")).toBeInTheDocument();
    expect(screen.getByLabelText("Planned route summary")).toHaveTextContent("10.0 km");
    expect(screen.getByLabelText("Planned route summary")).toHaveTextContent("100 m");
    expect(screen.getByText("Stored route could not refresh")).toBeInTheDocument();
    expect(screen.getByTestId("route-line")).toHaveTextContent("2");
    expect(routeOverlay).toHaveBeenLastCalledWith(
      expect.objectContaining({ surface: savedSurface }),
    );
    expect(screen.getByTestId("plan-viewport")).toHaveTextContent("[8,49,8.1,49.1]");
    mapPoint.value = { longitude: 8.05, latitude: 49.05 };
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));

    expect(screen.getByTestId("plan-viewport")).toHaveTextContent("[8,49,8.1,49.1]");
    vi.stubGlobal("navigator", {
      geolocation: {
        getCurrentPosition: (
          found: (position: { coords: { latitude: number; longitude: number } }) => void,
        ) => found({ coords: { latitude: 49, longitude: 8 } }),
      },
    });
    try {
      fireEvent.click(screen.getByRole("button", { name: "Plans" }));
      await act(async () => {});
      fireEvent.click(screen.getByRole("menuitem", { name: "New plan" }));
      await act(async () => {});

      expect(screen.getByDisplayValue("")).toBeInTheDocument();
      expect(screen.queryByLabelText("Planned route summary")).toBeNull();
      expect(screen.getByTestId("plan-viewport")).toHaveTextContent("[7.99,48.99,8.01,49.01]");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("waits for an opened plan and keeps its controls out of a failed load", () => {
    openedPlan.value = { isPending: true };
    const { rerender } = renderPage("/plan/4");

    expect(screen.getByText("Loading plan…")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();

    openedPlan.value = { isError: true, error: new Error("Plan not found") };
    rerender(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter initialEntries={["/plan/4"]}>
          <Routes>
            <Route path="/plan/:planId" element={<PlanPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByText("Plan not found")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("uses saved plan versions for subsequent replacements", async () => {
    const storedPlan = {
      id: 4,
      name: "Stored loop",
      profile: "trekking" as const,
      cues: false,
      published: false,
      version: 2,
      waypoints: [
        { longitude: 8, latitude: 49 },
        { longitude: 8.1, latitude: 49.1 },
      ],
      geometry: {
        type: "LineString" as const,
        coordinates: [
          [8, 49],
          [8.1, 49.1],
        ],
      },
      distanceMetres: 10_000,
      ascentMetres: 100,
      createdAt: "2026-09-15T09:00:00Z",
      updatedAt: "2026-09-15T09:00:00Z",
    };
    openedPlan.value = {
      data: {
        data: storedPlan,
      },
    };
    replace
      .mockResolvedValueOnce({ data: { ...storedPlan, version: 3 } })
      .mockResolvedValueOnce({ data: { ...storedPlan, version: 4, published: true } });
    const { client } = renderPage("/plan/4");
    await act(async () => {});
    const geometryKey = routeGeometryQuery("local", 4, 1).queryKey;
    seedQuery(client, geometryKey as readonly unknown[], {});

    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await act(async () => {});
    // Publishing takes effect only on the save that follows it.
    fireEvent.click(screen.getByRole("button", { name: "Published" }));
    expect(replace).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await act(async () => {});

    expect(client.getQueryState(geometryKey)?.isInvalidated).toBe(true);
    expect(replace.mock.calls[0]?.[0]).toMatchObject({ headers: { "If-Match": "2" } });
    expect(replace.mock.calls[1]?.[0]).toMatchObject({
      headers: { "If-Match": "3" },
      data: expect.objectContaining({ published: true }),
    });
  });

  it("shows the turn cues switch with the loaded plan's turn count and sends it on save", async () => {
    const storedPlan = {
      id: 4,
      name: "Stored loop",
      profile: "trekking" as const,
      cues: false,
      published: false,
      version: 2,
      waypoints: [
        { longitude: 8, latitude: 49 },
        { longitude: 8.1, latitude: 49.1 },
      ],
      geometry: {
        type: "LineString" as const,
        coordinates: [
          [8, 49],
          [8.1, 49.1],
        ],
      },
      distanceMetres: 10_000,
      ascentMetres: 100,
      createdAt: "2026-09-15T09:00:00Z",
      updatedAt: "2026-09-15T09:00:00Z",
    };
    openedPlan.value = { data: { data: storedPlan } };
    replace.mockResolvedValueOnce({ data: { ...storedPlan, version: 3, cues: true } });
    renderPage("/plan/4");
    await act(async () => {});

    const toggle = screen.getByRole("button", { name: "Turn cues" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await act(async () => {});

    expect(replace.mock.calls[0]?.[0]).toMatchObject({
      data: expect.objectContaining({ cues: true }),
    });
  });

  it("does not reroute after changing only the plan name", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));
    expect(preview).toHaveBeenCalledOnce();

    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "No detour" } });
    act(() => vi.advanceTimersByTime(300));

    expect(preview).toHaveBeenCalledOnce();
  });

  it("routes with the profile chosen from the route type control", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Route type" }));
    act(() => vi.advanceTimersByTime(0));
    fireEvent.click(screen.getByRole("menuitem", { name: "Gravel" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    act(() => vi.advanceTimersByTime(300));

    expect(preview).toHaveBeenCalledWith(
      expect.objectContaining({ data: expect.objectContaining({ profile: "gravel" }) }),
      expect.anything(),
    );
  });

  it("marks the first waypoint as start, the last as finish, and the middle ones by number", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });

    fireEvent.click(map);
    expect(
      screen.getByRole("group", { name: "Drag Start waypoint to reorder" }),
    ).not.toHaveAttribute("title");
    expect(screen.getByRole("img", { name: "Start waypoint" })).toBeInTheDocument();
    expect(screen.queryByRole("img", { name: "Finish waypoint" })).toBeNull();

    mapPoint.value = { longitude: 8.1, latitude: 49 };
    fireEvent.click(map);
    expect(screen.getByRole("img", { name: "Finish waypoint" })).toBeInTheDocument();
    expect(
      screen.getByRole("group", { name: "Drag Finish waypoint to reorder" }),
    ).toBeInTheDocument();

    mapPoint.value = { longitude: 8.2, latitude: 49 };
    fireEvent.click(map);
    expect(screen.getByRole("img", { name: "Waypoint 2" })).toHaveTextContent("2");
    expect(screen.getByRole("group", { name: "Drag Waypoint 2 to reorder" })).toHaveTextContent(
      "2",
    );
    expect(screen.getByRole("img", { name: "Finish waypoint" })).toBeInTheDocument();
  });

  it("settles a clicked waypoint onto the road beside it, as one step to undo", async () => {
    snap.mockImplementationOnce(async () => ({
      data: { longitude: 8.0004, latitude: 49.0003, snapped: true },
    }));
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    await act(async () => {});

    expect(snap).toHaveBeenCalledWith({ longitude: 8, latitude: 49 });
    expect(waypointRows()[0]).toContain("49.0003, 8.0004");
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(screen.queryAllByRole("listitem")).toHaveLength(0);
  });

  it("asks to settle a click on a wrapped world at the longitude it stands for", async () => {
    renderPage();

    mapPoint.value = { longitude: 368, latitude: 49 };
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    await act(async () => {});

    expect(snap).toHaveBeenCalledWith({ longitude: 8, latitude: 49 });
  });

  it("inserts map clicks into the nearest leg and appends at the final endpoint, with Alt, or before two waypoints", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });

    mapPoint.value = { longitude: 8, latitude: 49 };
    fireEvent.click(map);
    mapPoint.value = { longitude: 8.2, latitude: 49 };
    fireEvent.click(map);
    expect(waypointRows()[1]).toContain("49.0000, 8.2000");

    mapPoint.value = { longitude: 8.1, latitude: 49.01 };
    fireEvent.click(map);
    expect(waypointRows()[1]).toContain("49.0100, 8.1000");
    expect(waypointRows()[2]).toContain("49.0000, 8.2000");

    mapPoint.value = { longitude: 9, latitude: 50 };
    fireEvent.click(map);
    expect(waypointRows()[3]).toContain("50.0000, 9.0000");

    mapPoint.value = { longitude: 10, latitude: 50 };
    fireEvent.click(map, { altKey: true });
    expect(waypointRows()[4]).toContain("50.0000, 10.0000");
    act(() => vi.advanceTimersByTime(300));

    expect(preview).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.01 },
            { longitude: 8.2, latitude: 49 },
            { longitude: 9, latitude: 50 },
            { longitude: 10, latitude: 50 },
          ],
        }),
      }),
      expect.anything(),
    );
  });

  it("offers a place search only where a geocoder is configured", () => {
    renderPage();
    expect(screen.queryByRole("button", { name: "Search places" })).toBeNull();
  });

  it("adds searched places along the route, each settled onto the road, as one step", async () => {
    renderPage("/plan", { placeNames: true });
    const map = screen.getByRole("button", { name: "Plan route map" });
    mapPoint.value = { longitude: 8, latitude: 49 };
    fireEvent.click(map);
    mapPoint.value = { longitude: 8, latitude: 49.3 };
    fireEvent.click(map);
    snap.mockClear();

    searchPicks.value = [
      { name: "Late", longitude: 8.01, latitude: 49.25 },
      { name: "Early", longitude: 8.01, latitude: 49.05 },
    ];
    fireEvent.click(screen.getByRole("button", { name: "Search places" }));
    await act(async () => {});

    const rows = waypointRows();
    expect(rows).toHaveLength(4);
    expect(rows[1]).toContain("49.0500, 8.0100");
    expect(rows[2]).toContain("49.2500, 8.0100");
    expect(rows[3]).toContain("49.3000, 8.0000");
    expect(snap).toHaveBeenCalledTimes(2);
    expect(snap).toHaveBeenCalledWith({ longitude: 8.01, latitude: 49.05 });

    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(waypointRows()).toHaveLength(2);
  });

  it("previews, commits, and cancels full-row waypoint reordering from its grip affordance", async () => {
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1 },
            { longitude: 8.2, latitude: 49.2 },
          ],
          geometry: {
            type: "LineString",
            coordinates: [
              [8, 49],
              [8.1, 49.1],
              [8.2, 49.2],
            ],
          },
          distanceMetres: 10_000,
          ascentMetres: 100,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage("/plan/4");
    await act(async () => {});
    act(() => vi.advanceTimersByTime(300));
    preview.mockClear();

    const first = screen.getByRole("group", { name: "Drag Start waypoint to reorder" });
    const third = screen.getByRole("group", { name: "Drag Finish waypoint to reorder" });
    const rows = () =>
      Array.from(screen.getByRole("list", { name: "Waypoints" }).querySelectorAll("li"));
    const rowIDs = () => rows().map((row) => row.getAttribute("data-waypoint-id"));
    expect(first).not.toHaveAttribute("title", "the row carries no tooltip over the map");
    expect(first).toHaveAttribute("draggable", "true");
    expect(first).toHaveClass("flex", "min-w-0", "flex-1", "items-center");
    expect(first.querySelector(".tabler-icon-grip-vertical")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete waypoint 1" }).previousElementSibling).toBe(
      first,
    );
    expect(screen.getByRole("button", { name: "Move Waypoint 2 up" })).toBeInTheDocument();

    const list = screen.getByRole("list", { name: "Waypoints" });
    expect(list).not.toHaveAttribute("data-dragging");

    const dataTransfer = { effectAllowed: "", setData: vi.fn(), setDragImage: vi.fn() };
    fireEvent.dragStart(first, { dataTransfer });
    // Snapping fights the browser's own scrolling while a row is in hand.
    expect(list).toHaveAttribute("data-dragging");
    expect(dataTransfer.setDragImage).toHaveBeenCalledWith(
      first,
      expect.any(Number),
      expect.any(Number),
    );
    fireEvent.dragOver(third);
    expect(rowIDs()).toEqual(["1", "2", "0"]);
    act(() => vi.advanceTimersByTime(300));
    expect(preview).not.toHaveBeenCalled();
    fireEvent.dragEnd(first);
    expect(rowIDs()).toEqual(["0", "1", "2"]);
    fireEvent.dragStart(screen.getByRole("button", { name: "Delete waypoint 1" }));
    expect(rowIDs()).toEqual(["0", "1", "2"]);

    fireEvent.dragStart(first);
    fireEvent.dragOver(third);
    fireEvent.drop(third);
    act(() => vi.advanceTimersByTime(300));

    expect(rowIDs()).toEqual(["1", "2", "0"]);
    expect(firstWaypointCoordinates()).toContain("49.1000, 8.1000");
    expect(preview).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({
          waypoints: [
            { longitude: 8.1, latitude: 49.1 },
            { longitude: 8.2, latitude: 49.2 },
            { longitude: 8, latitude: 49 },
          ],
        }),
      }),
      expect.anything(),
    );
  });

  it("arms avoid mode from the map control and adds an area instead of a waypoint", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });

    fireEvent.click(map);
    mapPoint.value = { longitude: 8.2, latitude: 49.2 };
    fireEvent.click(map);
    expect(waypointRows()).toHaveLength(2);

    mapPoint.value = { longitude: 8.5, latitude: 49.5 };
    fireEvent.click(screen.getByRole("button", { name: "Avoid an area" }));
    fireEvent.click(map);

    expect(waypointRows()).toHaveLength(2);
    expect(screen.getByText("1 area")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Avoid an area" })).toBeInTheDocument();

    act(() => vi.advanceTimersByTime(300));
    expect(preview).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({
          avoid: [{ longitude: 8.5, latitude: 49.5, radiusMetres: 250 }],
        }),
      }),
      expect.anything(),
    );
  });

  it("adds nothing when a marker is clicked, whether placing waypoints or avoided areas", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });
    fireEvent.click(map);
    fireEvent.click(screen.getByRole("button", { name: "Avoid an area" }));
    mapPoint.value = { longitude: 8.5, latitude: 49.5 };
    fireEvent.click(map);

    fireEvent.click(screen.getByRole("img", { name: "Start waypoint" }));
    fireEvent.click(screen.getByRole("img", { name: "Avoided area centre" }));
    expect(waypointRows()).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "Avoid an area" }));
    fireEvent.click(screen.getByRole("img", { name: "Avoided area centre" }));
    fireEvent.click(screen.getByRole("img", { name: "Avoided area edge, drag to resize" }));
    expect(screen.getByText("1 area")).toBeInTheDocument();

    fireEvent.click(map);
    expect(screen.getByText("2 areas")).toBeInTheDocument();
  });

  it("moves an avoided area's circle and edge handle with its centre, as one step to undo", () => {
    renderPage();
    mapPoint.value = { longitude: 8.5, latitude: 0 };
    fireEvent.click(screen.getByRole("button", { name: "Avoid an area" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    const circleCentre = () => {
      const ring: number[][] = JSON.parse(screen.getByTestId("plan-avoid").dataset.geometry ?? "{}")
        .geometry.coordinates[0][0];
      const longitudes = ring.map(([longitude = 0]) => longitude);
      return (Math.min(...longitudes) + Math.max(...longitudes)) / 2;
    };
    // On the equator the edge sits this far east of the centre.
    const edgeOffset = 250 / 111_320;
    const handleAt = (longitude: number) => markerMoveHandlers.has(`${longitude},0`);
    expect(circleCentre()).toBeCloseTo(8.5);

    act(() => markerMoveHandlers.get("8.5,0")?.({ lngLat: { lng: 9, lat: 0 } }));
    expect(circleCentre()).toBeCloseTo(9);
    expect(handleAt(9 + edgeOffset)).toBe(true);

    act(() => markerDragHandlers.get("9,0")?.({ lngLat: { lng: 9.1, lat: 0 } }));
    expect(circleCentre()).toBeCloseTo(9.1);
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(circleCentre()).toBeCloseTo(8.5);
  });

  it("disarms avoid mode on Escape without adding an area", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Avoid an area" }));

    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));

    expect(screen.queryByRole("button", { name: "Delete avoided area" })).toBeNull();
    expect(waypointRows()).toHaveLength(1);
  });

  it("sends a waypoint's straight flag and skips settling a straight waypoint dragged along the map", async () => {
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1, straight: true },
          ],
          geometry: {
            type: "LineString",
            coordinates: [
              [8, 49],
              [8.1, 49.1],
            ],
          },
          distanceMetres: 10_000,
          ascentMetres: 100,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage("/plan/4");
    await act(async () => {});
    act(() => vi.advanceTimersByTime(300));

    expect(
      screen.getByRole("button", { name: "Route to Finish waypoint normally" }),
    ).toBeInTheDocument();
    expect(preview).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1, straight: true },
          ],
        }),
      }),
      expect.anything(),
    );

    snap.mockClear();
    act(() => markerDragHandlers.get("8.1,49.1")?.({ lngLat: { lng: 8.1005, lat: 49.1005 } }));
    expect(snap).not.toHaveBeenCalled();
    expect(waypointRows()[1]).toContain("49.1005, 8.1005");
  });

  it("toggles a waypoint's straight leg from its row, never offering it on the first waypoint", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });
    fireEvent.click(map);
    mapPoint.value = { longitude: 8.1, latitude: 49.1 };
    fireEvent.click(map);

    expect(screen.queryByRole("button", { name: /Straight line to Start waypoint/ })).toBeNull();
    const toggle = screen.getByRole("button", { name: "Straight line to Finish waypoint" });
    fireEvent.click(toggle);
    expect(
      screen.getByRole("button", { name: "Route to Finish waypoint normally" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Route to Finish waypoint normally" }),
    ).toHaveAttribute("aria-pressed", "true");
  });

  it("folds a long plan to its ends and the waypoint in focus, lighting a folded run on hover", async () => {
    const count = 10;
    const stops = Array.from({ length: count }, (_, index) => ({
      longitude: 8 + index * 0.01,
      latitude: 49,
    }));
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Long loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: stops,
          geometry: {
            type: "LineString",
            coordinates: stops.map(({ longitude, latitude }) => [longitude, latitude]),
          },
          distanceMetres: 6_600,
          ascentMetres: 10,
          waypointProgress: stops.map((_, index) => ({ distanceMetres: index * 730 })),
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage("/plan/4");
    await act(async () => {});
    const rowIDs = () =>
      Array.from(screen.getByRole("list", { name: "Waypoints" }).querySelectorAll("li")).map(
        (row) => row.getAttribute("data-waypoint-id") ?? "gap",
      );
    const litLine = () =>
      JSON.parse(screen.getByTestId("plan-hidden-run").dataset.geometry ?? "{}").features[0]
        ?.geometry.coordinates ?? [];

    expect(rowIDs()).toEqual(["0", "gap", "9"]);
    const run = screen.getByRole("button", { name: /8 more waypoints/ });
    fireEvent.mouseEnter(run);
    expect(litLine().length).toBeGreaterThan(1);
    fireEvent.mouseLeave(run);
    expect(litLine()).toEqual([]);

    fireEvent.mouseEnter(screen.getByRole("img", { name: "Waypoint 5" }));
    expect(rowIDs()).toEqual(["0", "gap", "3", "4", "5", "gap", "9"]);

    fireEvent.click(screen.getByRole("button", { name: /2 more waypoints/ }));
    expect(rowIDs()).toEqual(["0", "1", "2", "3", "4", "5", "gap", "9"]);
    // A new focus folds what was opened again.
    fireEvent.mouseEnter(screen.getByRole("img", { name: "Waypoint 8" }));
    expect(rowIDs()).toEqual(["0", "gap", "6", "7", "8", "9"]);
  });

  it("deletes a saved plan after confirming, then starts a new one", async () => {
    vi.useRealTimers();
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Stored loop",
          profile: "trekking",
          cues: false,
          published: true,
          version: 2,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8.1, latitude: 49.1 },
          ],
          geometry: { type: "LineString", coordinates: [] },
          distanceMetres: 10_000,
          ascentMetres: 100,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    remove
      .mockRejectedValueOnce(new Error("Plan changed since it was read"))
      .mockResolvedValue({ status: 204 });
    renderPage("/plan/4");
    await act(async () => {});

    await userEvent.click(screen.getByRole("button", { name: "Plans" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Delete this plan…" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(
      "It is removed from every rider's Wahoo. This cannot be undone.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete plan" }));
    // A refused delete says why where the reader is looking: in the dialog, still open.
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Could not delete plan: Plan changed since it was read",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete plan" }));

    expect(remove).toHaveBeenCalledWith({ planId: 4, headers: { "If-Match": "2" } });
    expect(await screen.findByDisplayValue("")).toBeInTheDocument();
  });

  it("publishes a new plan on its first save when Published is chosen", async () => {
    create.mockResolvedValue({ data: { id: 7, version: 1 } });
    replace.mockResolvedValue({ data: { id: 7, version: 2, published: true } });
    renderPage();

    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Fresh" } });
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Published" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await act(async () => {});

    expect(replace).toHaveBeenCalledWith({
      planId: 7,
      data: expect.objectContaining({ name: "Fresh", published: true }),
      headers: { "If-Match": "1" },
    });
  });

  it("says so on the saved draft when publishing a new plan fails", async () => {
    create.mockResolvedValue({ data: { id: 7, version: 1 } });
    replace.mockRejectedValue(new Error("Routing unavailable"));
    openedPlan.value = {
      data: {
        data: {
          id: 7,
          name: "Fresh",
          profile: "trekking",
          cues: false,
          published: false,
          version: 1,
          waypoints: [
            { longitude: 8, latitude: 49 },
            { longitude: 8, latitude: 49 },
          ],
          geometry: { type: "LineString", coordinates: [] },
          distanceMetres: 0,
          ascentMetres: 0,
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    renderPage();

    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Fresh" } });
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Published" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await act(async () => {});

    expect(screen.getByDisplayValue("Fresh")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Saved as a draft, but publishing failed: Routing unavailable",
    );
  });

  it("lights a folded run only once the route is drawn for the waypoints around it", async () => {
    const stops = Array.from({ length: 10 }, (_, index) => ({
      longitude: 8 + index * 0.01,
      latitude: 49,
    }));
    openedPlan.value = {
      data: {
        data: {
          id: 4,
          name: "Long loop",
          profile: "trekking",
          cues: false,
          published: false,
          version: 2,
          waypoints: stops,
          geometry: {
            type: "LineString",
            coordinates: stops.map(({ longitude, latitude }) => [longitude, latitude]),
          },
          distanceMetres: 6_600,
          ascentMetres: 10,
          waypointProgress: stops.map((_, index) => ({ distanceMetres: index * 730 })),
          createdAt: "2026-09-15T09:00:00Z",
          updatedAt: "2026-09-15T09:00:00Z",
        },
      },
    };
    preview.mockImplementation(straightRouter);
    renderPage("/plan/4");
    act(() => vi.runAllTimers());
    const lit = () =>
      JSON.parse(screen.getByTestId("plan-hidden-run").dataset.geometry ?? "{}").features[0]
        ?.geometry.coordinates ?? [];

    // Into the first leg, which puts every waypoint after it one place further along.
    mapPoint.value = { longitude: 8.005, latitude: 49 };
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.mouseEnter(screen.getByRole("img", { name: "Waypoint 9" }));
    fireEvent.mouseEnter(screen.getByRole("button", { name: /6 more waypoints/ }));
    expect(lit()).toEqual([]);

    // Once for the preview, and once for the morph its answer starts.
    act(() => vi.runAllTimers());
    act(() => vi.runAllTimers());
    // From the start to the row after the run, which held the one before it a moment ago.
    expect(lit().at(0)).toEqual([8, 49]);
    expect(lit().at(-1)).toEqual([8.06, 49]);
  });

  it("mounts a folded run's highlight after the route's own layers, whenever those come back", () => {
    const stops = Array.from({ length: 10 }, (_, index) => ({
      longitude: 8 + index * 0.01,
      latitude: 49,
    }));
    preview.mockImplementation(straightRouter);
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });
    for (const stop of stops) {
      mapPoint.value = stop;
      fireEvent.click(map);
    }
    const highlight = () => screen.queryByTestId("plan-hidden-run-line");
    const route = () => screen.queryByTestId("route-line");
    // Once for the preview, and once for the morph its answer starts.
    const settleRoute = () => {
      act(() => vi.runAllTimers());
      act(() => vi.runAllTimers());
    };
    settleRoute();
    expect(route()).not.toBeNull();
    expect(highlight()).toBeNull();

    // An edit takes the route's layers down; the highlight must not be up before them.
    mapPoint.value = { longitude: 8.1, latitude: 49 };
    fireEvent.click(map);
    fireEvent.mouseEnter(screen.getByRole("button", { name: /more waypoints/ }));
    expect(route()).toBeNull();
    expect(highlight()).toBeNull();

    settleRoute();
    expect(route()).not.toBeNull();
    expect(highlight()).not.toBeNull();
  });

  it("draws a pressed waypoint and its legs straight before the click lands, and drops it on a pan", () => {
    renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });
    const drawn = () =>
      JSON.parse(screen.getByTestId("plan-transition").dataset.geometry ?? "{}").features.map(
        (leg: { properties: { provisional: boolean } }) => leg.properties.provisional,
      );
    fireEvent.click(map);
    mapPoint.value = { longitude: 8.1, latitude: 49.1 };
    fireEvent.mouseDown(map);

    expect(drawn()).toEqual([true]);
    fireEvent.click(screen.getByRole("button", { name: "Pan map" }));
    expect(drawn()).toEqual([]);

    fireEvent.mouseDown(map);
    fireEvent.click(map);
    // Placed but not yet routed: still straight, and its row claims no distance.
    expect(drawn()).toEqual([true]);
    expect(waypointRows()[1]).not.toMatch(/km/);
  });

  it("drops a pressed waypoint and its legs once the press is let go of off the map", () => {
    const { container } = renderPage();
    const map = screen.getByRole("button", { name: "Plan route map" });
    const ghost = () => container.querySelector(".opacity-60.rounded-full");
    const drawnLegs = () =>
      JSON.parse(screen.getByTestId("plan-transition").dataset.geometry ?? "{}").features;
    fireEvent.click(map);
    mapPoint.value = { longitude: 8.1, latitude: 49.1 };

    fireEvent.mouseDown(map);
    expect(ghost()).not.toBeNull();
    fireEvent.mouseUp(document.body);
    act(() => vi.advanceTimersByTime(0));

    expect(ghost()).toBeNull();
    expect(drawnLegs()).toEqual([]);
    expect(waypointRows()).toHaveLength(1);

    fireEvent.mouseDown(map);
    fireEvent.mouseUp(map);
    // The ghost stands until the click that follows, so nothing blinks between them.
    expect(ghost()).not.toBeNull();
    fireEvent.click(map);
    expect(ghost()).toBeNull();
    expect(waypointRows()).toHaveLength(2);
  });
});

describe("avoidRadiusTo", () => {
  it("measures from the centre to the dragged edge and keeps to the service's bounds", async () => {
    const { avoidRadiusTo } = await import("./PlanPage");
    const centre = { longitude: 8, latitude: 0 };

    expect(avoidRadiusTo(centre, { longitude: 8 + 1000 / 111_320, latitude: 0 })).toBe(1000);
    expect(avoidRadiusTo(centre, centre)).toBe(10);
    expect(avoidRadiusTo(centre, { longitude: 9, latitude: 0 })).toBe(5000);
  });
});

describe("the enabled regions", () => {
  const regions = ["europe/germany/hessen"];
  const clickMap = (longitude: number, latitude: number) => {
    mapPoint.value = { longitude, latitude };
    const map = screen.getByRole("button", { name: "Plan route map" });
    fireEvent.mouseDown(map);
    fireEvent.click(map);
  };
  const drawnStretches = () =>
    JSON.parse(screen.getByTestId("plan-leaving").dataset.geometry ?? "null").geometry.coordinates;
  const leavingPreview = {
    geometry: {
      type: "LineString",
      coordinates: [
        [8, 49],
        [8.6, 49.1],
        [8.6, 49.2],
        [8.1, 49.3],
      ],
    },
    distanceMetres: 90_000,
    ascentMetres: 10,
    waypointProgress: [{ distanceMetres: 0 }, { distanceMetres: 90_000 }],
    outside: [{ startIndex: 0, endIndex: 2, fromWaypoint: 0, toWaypoint: 1 }],
  };
  const storedOutside = (published: boolean) => ({
    data: {
      data: {
        ...leavingPreview,
        id: 4,
        name: "Stored loop",
        profile: "trekking",
        cues: false,
        published,
        version: 2,
        waypoints: [
          { longitude: 8, latitude: 49 },
          { longitude: 8.1, latitude: 49.3 },
        ],
        createdAt: "2026-09-15T09:00:00Z",
        updatedAt: "2026-09-15T09:00:00Z",
      },
    },
  });

  it("frames a blank draft until the rider's own position arrives", async () => {
    let found: (position: { coords: { latitude: number; longitude: number } }) => void = () => {};
    vi.stubGlobal("navigator", {
      geolocation: {
        getCurrentPosition: (answer: typeof found) => {
          found = answer;
        },
      },
    });
    const viewport = () => screen.getByTestId("plan-viewport");
    try {
      const { unmount } = renderPage("/plan", {}, regions);
      expect(viewport()).toHaveTextContent("[7.5,48.5,8.5,49.5]");

      act(() => found({ coords: { latitude: 49, longitude: 8 } }));
      expect(viewport()).toHaveTextContent("[7.99,48.99,8.01,49.01]");

      // A position answered once the map has been moved leaves it alone.
      unmount();
      renderPage("/plan", {}, regions);
      fireEvent.click(screen.getByRole("button", { name: "Pan map" }));
      act(() => found({ coords: { latitude: 49, longitude: 8 } }));
      expect(viewport()).toHaveTextContent("[7.5,48.5,8.5,49.5]");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("greys out the map outside them, and nothing while none is chosen", () => {
    const { unmount } = renderPage("/plan", {}, regions);
    const shade = () =>
      JSON.parse(screen.getByTestId("plan-outside").dataset.geometry ?? "null").geometry
        .coordinates;
    expect(shade()).toHaveLength(1);
    // The world's outline, and the region as the hole in it.
    expect(shade()[0]).toHaveLength(2);
    unmount();

    renderPage();
    expect(shade()).toEqual([]);
  });

  it("refuses a waypoint outside, says so there, and takes the next one inside", () => {
    renderPage("/plan", {}, regions);
    clickMap(9, 49);

    expect(screen.getByRole("alert")).toHaveTextContent("Outside the enabled regions");
    expect(screen.queryAllByRole("listitem")).toHaveLength(0);
    expect(snap).not.toHaveBeenCalledWith({ longitude: 9, latitude: 49 });

    clickMap(8, 49);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(waypointRows()).toHaveLength(1);
  });

  it("says nothing about a press outside that pans the map", () => {
    renderPage("/plan", {}, regions);
    clickMap(9, 49);
    expect(screen.getByRole("alert")).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("button", { name: "Plan route map" }));
    fireEvent.click(screen.getByRole("button", { name: "Pan map" }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("explains that nothing can be planned while no enabled region has a border", () => {
    const { unmount } = renderPage("/plan", {}, [BORDERLESS]);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The enabled region has no known border, so nothing can be planned. Choose another one on the Admin page, under Map.",
    );
    clickMap(8, 49);
    expect(screen.getByText("The enabled region has no known border")).toBeInTheDocument();
    expect(screen.queryByText("Outside the enabled regions")).toBeNull();
    unmount();

    renderPage("/plan", {}, [BORDERLESS, ...regions]);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("puts a waypoint dragged outside back where it was", () => {
    renderPage("/plan", {}, regions);
    clickMap(8, 49);
    act(() => markerDragHandlers.get("8,49")?.({ lngLat: { lng: 9, lat: 49 } }));

    expect(screen.getByRole("alert")).toHaveTextContent("Outside the enabled regions");
    expect(firstWaypointCoordinates()).toContain("49.0000, 8.0000");
  });

  it("adds only the picked places inside, and says so when none is", () => {
    searchPicks.value = [
      { name: "Out", longitude: 9, latitude: 49 },
      { name: "In", longitude: 8.2, latitude: 49 },
    ];
    renderPage("/plan", { placeNames: true }, regions);
    fireEvent.click(screen.getByRole("button", { name: "Search places" }));
    expect(waypointRows()).toHaveLength(1);
    expect(firstWaypointCoordinates()).toContain("49.0000, 8.2000");

    searchPicks.value = [{ name: "Out", longitude: 9, latitude: 49 }];
    fireEvent.click(screen.getByRole("button", { name: "Search places" }));
    expect(waypointRows()).toHaveLength(1);
    expect(screen.getByRole("alert")).toHaveTextContent("Outside the enabled regions");
  });

  it("marks where the route leaves them and does not save it", () => {
    preview.mockImplementation((_, callbacks) => callbacks.onSuccess({ data: leavingPreview }));
    renderPage("/plan", {}, regions);
    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Loop" } });
    clickMap(8, 49);
    clickMap(8.1, 49.3);
    act(() => vi.advanceTimersByTime(5_000));

    expect(screen.getByRole("alert")).toHaveTextContent(
      "The route leaves the enabled regions between waypoints 1 and 2. Add or move a waypoint to keep it inside.",
    );
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("shows the service's refusal of a waypoint beside Save, not over the map", () => {
    preview.mockImplementation((_, callbacks) =>
      callbacks.onError(
        new ApiError(400, "outside_regions", "waypoint 2 is outside the enabled regions"),
      ),
    );
    renderPage();
    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Loop" } });
    clickMap(8, 49);
    clickMap(9, 49);
    act(() => vi.advanceTimersByTime(300));

    expect(screen.getByRole("alert")).toHaveTextContent(
      "Waypoint 2 is outside the enabled regions. Move or delete it.",
    );
    expect(screen.queryByText("Preview unavailable")).toBeNull();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("keeps a stored draft's line outside, to be renamed but not published", async () => {
    openedPlan.value = storedOutside(false);
    renderPage("/plan/4", {}, regions);
    await act(async () => vi.advanceTimersByTime(1_000));

    expect(preview).not.toHaveBeenCalled();
    expect(
      screen.getByText(
        "This saved route leaves the enabled regions. It stays as it is and can be renamed, but not published.",
      ),
    ).toBeInTheDocument();
    expect(drawnStretches()).toEqual([
      [
        [8, 49],
        [8.6, 49.1],
        [8.6, 49.2],
      ],
    ]);
    fireEvent.change(screen.getByLabelText("Plan name"), { target: { value: "Renamed" } });
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Published" }));
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("asks for a stored plan's route again only once it changes, and takes the stored one back", async () => {
    openedPlan.value = storedOutside(true);
    preview.mockImplementation((_, callbacks) =>
      callbacks.onSuccess({ data: { ...leavingPreview, outside: undefined } }),
    );
    renderPage("/plan/4", {}, regions);
    await act(async () => vi.advanceTimersByTime(1_000));
    expect(screen.getByText(/can be renamed or unpublished/)).toBeInTheDocument();

    clickMap(8.2, 49.1);
    await act(async () => vi.advanceTimersByTime(5_000));
    expect(preview).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/enabled regions/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await act(async () => vi.advanceTimersByTime(5_000));
    expect(preview).toHaveBeenCalledTimes(1);
    expect(screen.getByText(/can be renamed or unpublished/)).toBeInTheDocument();
  });
});

describe("the turn preview", () => {
  const turn = (text: string, distanceMetres: number, longitude: number) => ({
    turn: "left",
    text,
    distanceMetres,
    longitude,
    latitude: 49,
  });
  const storedPlan = {
    id: 4,
    name: "Loop",
    profile: "trekking",
    published: true,
    cues: true,
    version: 2,
    waypoints: [
      { longitude: 8, latitude: 49 },
      { longitude: 8.04, latitude: 49 },
    ],
    geometry: {
      type: "LineString",
      coordinates: [
        [8, 49],
        [8.02, 49],
        [8.04, 49],
      ],
    },
    distanceMetres: 2_900,
    ascentMetres: 0,
    turns: [turn("Left onto Mill Lane", 730, 8.01), turn("Left onto High Street", 1_460, 8.02)],
    createdAt: "2026-09-15T09:00:00Z",
    updatedAt: "2026-09-15T09:00:00Z",
  };
  const rerouted = [turn("Left onto Station Road", 500, 8.007)];

  async function openPlan(cues = true, turns = storedPlan.turns) {
    preview.mockImplementation(
      (_variables: unknown, callbacks: { onSuccess: (value: unknown) => void }) =>
        callbacks.onSuccess({
          data: {
            geometry: storedPlan.geometry,
            distanceMetres: storedPlan.distanceMetres,
            ascentMetres: 0,
            turns: rerouted,
          },
        }),
    );
    openedPlan.value = { data: { data: { ...storedPlan, cues, turns } } };
    renderPage("/plan/4");
    await act(async () => {});
    act(() => vi.advanceTimersByTime(300));
  }
  const listed = () =>
    within(screen.getByRole("list", { name: "Turns" }))
      .getAllByRole("button")
      .map((row) => row.textContent);
  const openTurns = () => fireEvent.click(screen.getByRole("button", { name: /^Turns/ }));

  it("is offered only while the plan carries turn cues", async () => {
    await openPlan(false);
    expect(screen.queryByRole("button", { name: /^Turns/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Turn cues" }));
    expect(screen.getByRole("button", { name: "Turns · 2" })).toBeInTheDocument();
  });

  it("lists a saved plan's own turns, and a changed plan's as routed again", async () => {
    await openPlan();
    openTurns();
    expect(listed()).toEqual(["Left onto Mill Lane730 m", "Left onto High Street1.5 km"]);

    fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
    act(() => vi.advanceTimersByTime(300));
    expect(listed()).toEqual(["Left onto Station Road500 m"]);
  });

  it("opens a turn on a card, steps on from it and frames the plan when it closes", async () => {
    await openPlan();
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));

    const card = screen.getByRole("region", { name: "Turn preview" });
    expect(card).toHaveTextContent("Left onto Mill Lane");
    expect(card).toHaveTextContent("730 m · next in 730 m");
    expect(within(card).getByRole("button", { name: "Previous turn" })).toBeDisabled();
    expect(camera.easeTo.mock.lastCall?.[0]).toMatchObject({ center: [8.01, 49] });
    expect(camera.easeTo.mock.lastCall?.[0].bearing).toBeCloseTo(90, 0);

    fireEvent.click(within(card).getByRole("button", { name: "Next turn" }));
    expect(card).toHaveTextContent("Left onto High Street");
    expect(card).toHaveTextContent("last turn");
    expect(screen.getByRole("button", { name: /High Street/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(camera.fitBounds).not.toHaveBeenCalled();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("region", { name: "Turn preview" })).not.toBeInTheDocument();
    expect(camera.fitBounds.mock.lastCall?.[1]).toMatchObject({ bearing: 0 });
    expect(listed()).toHaveLength(2);
  });

  it("places no waypoint while a turn is shown", async () => {
    await openPlan();
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Close the turn preview" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan route map" }));
    expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();
  });

  it("keeps the card of a route's only turn open without a slider to move", async () => {
    await openPlan(true, [turn("Left onto Mill Lane", 730, 8.01)]);
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
    const card = screen.getByRole("region", { name: "Turn preview" });
    expect(within(card).queryByRole("slider")).not.toBeInTheDocument();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(card).not.toBeInTheDocument();
    expect(camera.fitBounds).toHaveBeenCalledOnce();
  });

  it("numbers the slider as the card does", async () => {
    await openPlan();
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
    const slider = screen.getByRole("slider", { name: "Turn" });
    expect(slider).toHaveValue("1");

    fireEvent.change(slider, { target: { value: "2" } });
    expect(slider).toHaveValue("2");
    expect(screen.getByRole("region", { name: "Turn preview" })).toHaveTextContent(
      "Left onto High Street",
    );
  });

  it("gives the keyboard back to the turn's row when the card closes", async () => {
    await openPlan();
    openTurns();
    const row = screen.getByRole("button", { name: /Mill Lane/ });
    fireEvent.click(row);
    const close = screen.getByRole("button", { name: "Close the turn preview" });
    close.focus();
    fireEvent.click(close);
    expect(row).toHaveFocus();
  });

  it("holds the route's messages back while a card is open", async () => {
    await openPlan();
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
    act(() => vi.advanceTimersByTime(300));
    expect(screen.getByText(/route updated/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Station Road/ }));
    expect(screen.getByRole("region", { name: "Turn preview" })).toBeInTheDocument();
    expect(screen.queryByText(/route updated/)).not.toBeInTheDocument();
  });

  it("opens no turn of a route being calculated again", async () => {
    await openPlan();
    openTurns();
    fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
    fireEvent.click(screen.getAllByRole("button", { name: /Lane|Street|Road/ })[0] as HTMLElement);
    expect(screen.queryByRole("region", { name: "Turn preview" })).not.toBeInTheDocument();
  });

  it("gives up the strip for the card on a low, wide screen", async () => {
    const restore = window.matchMedia;
    window.matchMedia = (query: string) =>
      ({ ...restore(query), matches: query.includes("max-height") }) as MediaQueryList;
    try {
      await openPlan();
      openTurns();
      const strip = () => screen.queryByRole("region", { name: "Planned route" });
      expect(strip()).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
      expect(strip()).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Close the turn preview" }));
      expect(strip()).toBeInTheDocument();
    } finally {
      window.matchMedia = restore;
    }
  });

  it("closes the card when the route changes or the cues are switched off", async () => {
    await openPlan();
    openTurns();
    const card = () => screen.queryByRole("region", { name: "Turn preview" });
    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
    fireEvent.click(screen.getByRole("button", { name: "Reverse" }));
    expect(card()).not.toBeInTheDocument();
    expect(camera.fitBounds).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));

    fireEvent.click(screen.getByRole("button", { name: /Mill Lane/ }));
    expect(card()).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Turn cues" }));
    expect(card()).not.toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Turns" })).not.toBeInTheDocument();
    expect(camera.fitBounds).toHaveBeenCalledTimes(2);
  });
});
