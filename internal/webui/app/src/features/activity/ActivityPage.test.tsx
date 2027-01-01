/**
 * One ride's page, without a canvas.
 *
 * The map needs WebGL and the chart needs a laid-out DOM, so both are stood in
 * for by fakes that record what they were handed. What is asserted is the
 * agreement the page keeps: the ride it names is the ride it draws, and the
 * altitudes that arrive with the track are what the profile is built from.
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  activitiesQuery,
  activitySeriesQuery,
  activitySplitsQuery,
  activityTrackQuery,
  routeClimbsQuery,
  routesQuery,
  webUIConfigQuery,
} from "../../api/queries";
import type {
  Activity,
  ActivitySeriesName,
  ActivitySplit,
  ActivityTrack,
  Route as LibraryRoute,
  Position,
  RouteClimb,
  WebUIConfig,
} from "../../api/types";
import type { Profile } from "../../lib/profile";
import type { AlignedSeries } from "../../lib/rideSeries";
import { seedQuery } from "../../test/seedQuery";
import { isPlannerSeed } from "../plan/planner";
import { ActivityPage } from "./ActivityPage";

const ZONE = "Europe/Berlin";

const drawn = vi.hoisted(() => ({
  coordinates: [] as Position[],
  bounds: null as number[] | null,
  profiles: [] as Array<Profile | null>,
  series: [] as AlignedSeries[],
  virtual: undefined as boolean | undefined,
}));

vi.mock("./ActivityMap", () => ({
  ActivityMap: (props: {
    coordinates: Position[];
    bounds: number[];
    profile: Profile | null;
    expanded: boolean;
    virtual?: boolean;
    onExpandedChange: (expanded: boolean) => void;
  }) => {
    drawn.virtual = props.virtual;
    drawn.coordinates = props.coordinates;
    drawn.bounds = props.bounds;

    // Stands in for the real expand toggle inside ActivityMap's own map
    // controls, which this page's tests never mount a canvas to reach.
    const label = props.expanded ? "Collapse map" : "Expand map";
    return (
      <div data-testid="activity-map">
        <button
          type="button"
          aria-label={label}
          onClick={() => props.onExpandedChange(!props.expanded)}
        >
          {label}
        </button>
      </div>
    );
  },
}));

vi.mock("../routes/ElevationProfile", () => ({
  ElevationProfile: (props: { profile: Profile | null; series?: AlignedSeries[] }) => {
    drawn.profiles.push(props.profile);
    drawn.series = props.series ?? [];

    return <div data-testid="elevation-profile" />;
  },
}));

const RIDE: Activity = {
  id: "7",
  startedAt: "2026-08-26T08:00:00Z",
  distanceMetres: 30_000,
  movingSeconds: 3_600,
  elapsedSeconds: 4_000,
  ascentMetres: 300,
  typeId: 40,
  locationId: 0,
  indoor: false,
  provider: "wahoo",
};

const SENSORS: ActivitySeriesName[] = ["heartRate", "cadence", "power", "aheadOfPrediction"];

/** A track as the query hands it over, with or without altitudes. */
function track(withAltitude = true): ActivityTrack {
  const positions: Position[] = withAltitude
    ? [
        [8.4, 49, 110],
        [8.5, 49.1, 180],
        [8.6, 49.2, 140],
      ]
    : [
        [8.4, 49],
        [8.5, 49.1],
        [8.6, 49.2],
      ];

  return {
    bbox: [8.4, 49, 8.6, 49.2],
    coordinates: positions,
    state: "stored",
    availableSeries: SENSORS,
  };
}

/** A track whose barometer had not settled for the first two samples. */
function trackWithLeadingGap(): ActivityTrack {
  return {
    bbox: [8.4, 49, 8.6, 49.2],
    coordinates: [
      [8.3, 48.9],
      [8.4, 49],
      [8.5, 49.1, 180],
      [8.6, 49.2, 140],
    ],
    state: "stored",
  };
}

const LIBRARY_ROUTE: LibraryRoute = {
  provider: "veloplanner",
  sourceRouteId: 12,
  stageOrder: 2,
  title: "Alpine loop — Descent",
  sourceRouteName: "Alpine loop",
  routeName: "Descent",
  sourceRevision: "2026-08-17",
  contentHash: "hash",
  distanceMetres: 30_000,
  ascentMetres: 300,
  descentMetres: 300,
  maxGradientPercent: 8,
  pointCount: 900,
};

/** The same ride, recorded as a lap of the library route above. */
function matchedRide(routeCoverage = 1): Activity {
  return {
    ...RIDE,
    routeMatch: {
      provider: LIBRARY_ROUTE.provider,
      sourceRouteId: LIBRARY_ROUTE.sourceRouteId,
      stageOrder: LIBRARY_ROUTE.stageOrder,
      routeCoverage,
      rideCoverage: 0.98,
      direction: "forward",
    },
  };
}

function config(admin = false, planning = false): WebUIConfig {
  return {
    basemaps: [],
    sourceBaseUrls: {},
    timezone: ZONE,
    identity: { display: "rider@example.test", admin },
    planning,
  };
}

/** The state a navigation to `/plan` carried, read back out as JSON. */
function LocationState() {
  const { state } = useLocation();

  return <output data-testid="activity-page-location-state">{JSON.stringify(state)}</output>;
}

function show(
  recorded: ActivityTrack | null = track(),
  activityId: string = RIDE.id,
  heartRate?: (number | null)[],
  ride: Activity = RIDE,
  splits: ActivitySplit[] = [],
  library: LibraryRoute[] = [],
  climbs: RouteClimb[] = [],
  aheadOfPrediction?: (number | null)[],
  admin = false,
  planning = false,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, webUIConfigQuery().queryKey, config(admin, planning));
  seedQuery(client, activitiesQuery().queryKey, [ride]);
  // The bar's own ⌘K jump reads the library wherever it is mounted.
  seedQuery(client, routesQuery().queryKey, library);
  // The page's own guard: only a run of digits names a ride. Seeding under the
  // id the route actually carries is what keeps a test off the network, since
  // any key the page does not ask for leaves its query to fetch for real.
  const asked = /^\d+$/.test(activityId) ? activityId : null;
  if (asked !== null) {
    seedQuery(client, activitySplitsQuery(asked).queryKey, { splits });
    if (ride.routeMatch) {
      const { provider, sourceRouteId, stageOrder } = ride.routeMatch;
      seedQuery(client, routeClimbsQuery(provider, sourceRouteId, stageOrder).queryKey, {
        climbs,
      });
    }
    if (recorded) {
      seedQuery(client, activityTrackQuery(asked).queryKey, recorded);
    }
    if (heartRate) {
      seedQuery(client, activitySeriesQuery(asked, "heartRate").queryKey, {
        series: "heartRate",
        values: heartRate,
      });
    }
    if (aheadOfPrediction) {
      seedQuery(client, activitySeriesQuery(asked, "aheadOfPrediction").queryKey, {
        series: "aheadOfPrediction",
        values: aheadOfPrediction,
      });
    }
  }
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/activities/${activityId}`]}>
        <Routes>
          <Route path="activities/:activityId" element={<ActivityPage />} />
          <Route path="plan" element={<LocationState />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

/**
 * Every activity request this page makes is seeded, so one going out means a
 * query was missed and a test would be reaching for the network. React Query
 * swallows a throwing fetch, so what catches it is counting the calls.
 */
const fetched = vi.fn((target: unknown) =>
  Promise.reject(new Error(`a test asked for the network: ${String(target)}`)),
);

/** The activity paths asked for, which should always be none. */
function activityRequests(): string[] {
  return fetched.mock.calls
    .map(([target]) => String(target))
    .filter((path) => path.startsWith("/v1/activities"));
}

beforeEach(() => {
  drawn.coordinates = [];
  drawn.bounds = null;
  drawn.profiles = [];
  drawn.series = [];
  fetched.mockClear();
  vi.stubGlobal("fetch", fetched);
});

afterEach(() => {
  expect(activityRequests()).toEqual([]);
  vi.unstubAllGlobals();
});

describe("one ride's page", () => {
  // Measured, not predicted: the header used to round a ride's own moving time
  // to five minutes, which is a route estimate's manner rather than a record's.
  it("shows the ride's moving and elapsed times as measured", () => {
    show();

    expect(screen.getByText("Moving")).toBeInTheDocument();
    expect(screen.getByText("1 h")).toBeInTheDocument();
    expect(screen.getByText("1 h 6 min elapsed")).toBeInTheDocument();
  });

  it("hands the ride's fetched climbs to the panel", () => {
    show(
      track(),
      RIDE.id,
      undefined,
      matchedRide(),
      [],
      [LIBRARY_ROUTE],
      [
        {
          startMetres: 0,
          endMetres: 2000,
          distanceMetres: 2000,
          ascentMetres: 180,
          averageGradePercent: 6.2,
          maxGradePercent: 11.4,
          attempts: [
            { activityId: RIDE.id, riddenAt: RIDE.startedAt, seconds: 365, vamMetresPerHour: 890 },
          ],
        },
      ],
    );

    expect(screen.getByLabelText("By the climb")).toBeInTheDocument();
    expect(screen.getByText("Climb 1")).toBeInTheDocument();
  });

  it("says what the ride was ridden through, where it was asked about", () => {
    show(track(), RIDE.id, undefined, {
      ...RIDE,
      weather: {
        temperatureMinCelsius: 11.6,
        temperatureMaxCelsius: 18.2,
        windSpeedKmh: 14,
        precipitationMillimetres: 2.4,
        weatherCode: 61,
      },
    });

    expect(screen.getByText("12–18°, wind 14 km/h, 2.4 mm of rain")).toBeInTheDocument();
  });

  // The strip under the terrain is placed from the splits' clock: a ride that
  // took a minute a kilometre reaches its second hour sixty kilometres in.
  it("lays the ride's weather under the terrain, placed by the splits", () => {
    const hour = (at: string) => ({
      time: at,
      stepSeconds: 3600,
      temperatureCelsius: 12,
      apparentTemperatureCelsius: 10,
      precipitationMillimetres: 0,
      windSpeedKmh: 14,
      windDirectionDegrees: 240,
      weatherCode: 3,
      cloudCoverPercent: 55,
    });
    show(
      { ...track(), weather: [hour("2026-08-26T08:00:00Z"), hour("2026-08-26T08:30:00Z")] },
      RIDE.id,
      undefined,
      RIDE,
      Array.from({ length: 4 }, () => ({
        distanceMetres: 1000,
        movingSeconds: 600,
        ascentMetres: 0,
      })),
    );

    const tiles = within(screen.getByRole("list", { name: "Conditions" })).getAllByRole("listitem");
    expect(tiles).toHaveLength(2);
    expect(tiles[0]?.style.left).toBe("0px");
    expect(Number.parseFloat(tiles[1]?.style.left ?? "")).toBeGreaterThan(0);
  });

  // A ride matched to no route, or matched to one it rode no climb of, shows
  // no panel at all.
  it("shows no climbs panel for an unmatched ride", () => {
    show();

    expect(screen.queryByLabelText("By the climb")).not.toBeInTheDocument();
  });

  // Two near-identical figures say less than one.
  it("leaves out elapsed time for a ride that barely stopped", () => {
    show(track(), RIDE.id, undefined, { ...RIDE, elapsedSeconds: RIDE.movingSeconds + 30 });

    expect(screen.getByText("1 h")).toBeInTheDocument();
    expect(screen.queryByText(/elapsed/)).not.toBeInTheDocument();
  });

  it("names the ride and hands its track to the map", () => {
    show();

    expect(screen.getByRole("heading", { level: 1 }).textContent).toContain("2026");
    expect(screen.getByText(/30\.0 km/)).toBeInTheDocument();
    expect(screen.getByTestId("activity-map")).toBeInTheDocument();
    expect(drawn.bounds).toEqual([8.4, 49, 8.6, 49.2]);
    expect(drawn.coordinates).toEqual([
      [8.4, 49, 110],
      [8.5, 49.1, 180],
      [8.6, 49.2, 140],
    ]);
  });

  it("draws a profile from the altitudes the track carried", () => {
    show();

    expect(screen.getByTestId("elevation-profile")).toBeInTheDocument();
    expect(drawn.profiles.at(-1)?.samples.length).toBeGreaterThan(0);
  });

  // A ride recorded without altitudes is still a ride worth seeing on a map.
  it("draws the track alone when no altitude was recorded", () => {
    show(track(false));

    expect(screen.getByTestId("activity-map")).toBeInTheDocument();
    expect(screen.queryByTestId("elevation-profile")).not.toBeInTheDocument();
  });

  // The barometer warm-up leaves a leading run with no altitude on most rides;
  // that must not cost the whole ride its profile.
  it("draws a profile even when the recording starts before altitude was available", () => {
    show(trackWithLeadingGap());

    expect(screen.getByTestId("elevation-profile")).toBeInTheDocument();
    expect(drawn.profiles.at(-1)?.samples.length).toBeGreaterThan(0);
  });

  // Nothing is fetched until the rider asks: a ride can hold twenty thousand
  // samples, and five series nobody looked at would cost more than the track.
  it("draws no series until one is asked for", () => {
    show(track(), RIDE.id, [120, 148, 130]);

    expect(drawn.series).toEqual([]);
  });

  it("draws a series the rider turned on, over the profile's own samples", async () => {
    show(track(), RIDE.id, [120, 148, 130]);

    await userEvent.click(screen.getByRole("button", { name: /Heart rate/ }));

    expect(drawn.series).toHaveLength(1);
    expect(drawn.series[0]?.key).toBe("heartRate");
    expect(drawn.series[0]?.values).toHaveLength(drawn.profiles.at(-1)?.samples.length ?? 0);
    expect(drawn.series[0]?.values[0]).toBe(120);
  });

  // Served in seconds, read in minutes, and drawn against its own zero.
  it("draws the lead over the prediction in signed minutes", async () => {
    show(track(), RIDE.id, undefined, RIDE, [], [], [], [0, -90, 150]);

    await userEvent.click(screen.getByRole("button", { name: /Ahead of prediction/ }));

    const lead = drawn.series.find((one) => one.key === "aheadOfPrediction");
    expect(lead?.signed).toBe(true);
    expect(lead?.unit).toBe("min");
    const readings = (lead?.values ?? []).filter((value): value is number => value !== null);
    expect(Math.min(...readings)).toBeGreaterThanOrEqual(-1.5);
    expect(Math.max(...readings)).toBeLessThanOrEqual(2.5);
    expect(Math.max(...readings)).toBeGreaterThan(0);
  });

  it("offers no chip for a series the ride does not hold", () => {
    show({ ...track(), availableSeries: ["heartRate"] });

    expect(screen.getByRole("button", { name: "Heart rate" })).toBeInTheDocument();
    for (const name of [/^Power/, /Target power/, /Temperature/, /Estimated power/]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
  });

  it("puts the series away again when its chip is pressed a second time", async () => {
    show(track(), RIDE.id, [120, 148, 130]);

    const chip = screen.getByRole("button", { name: /Heart rate/ });
    await userEvent.click(chip);
    await userEvent.click(chip);

    expect(drawn.series).toEqual([]);
  });

  // A series the track named and the endpoint then answers 404 for: the only
  // failure that may read as "not recorded".
  it("says a series the ride never recorded is not there", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({ error: { code: "not_found", message: "no such series" } }, { status: 404 }),
      ),
    );
    show();

    await userEvent.click(screen.getByRole("button", { name: /Power/ }));

    expect(await screen.findByRole("button", { name: /Power.*not recorded/ })).toBeInTheDocument();
  });

  // Anything else is about the service, not about the bicycle.
  it("does not read an unreachable service as a series the ride never recorded", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({ error: { code: "unavailable", message: "try later" } }, { status: 503 }),
      ),
    );
    show();

    await userEvent.click(screen.getByRole("button", { name: /Heart rate/ }));

    expect(
      await screen.findByRole("button", { name: /Heart rate.*unavailable/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Heart rate/ }).textContent).not.toContain(
      "not recorded",
    );
  });

  it("shows a placeholder while the track is still loading", () => {
    // Uncached, so React Query falls through to a real fetch; stub it so the
    // request never settles and the page stays in its loading state.
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise(() => {})),
    );
    show(null);

    expect(screen.getByRole("status", { name: "Loading the recorded track" })).toBeInTheDocument();
  });

  // The three ways a ride has no line read differently to a rider: one is worth
  // waiting for, the others are not.
  it.each([
    ["pending" as const, "The ride's samples have not been read from Wahoo yet."],
    ["empty" as const, "This ride recorded too few positions to draw a line."],
    ["unreadable" as const, "The ride's recorded file could not be read."],
    ["indoor" as const, "This ride was recorded indoors, so there is no map."],
  ])("says why a %s ride has no line", (state, message) => {
    show({ coordinates: [], state });

    expect(screen.getByText(message)).toBeInTheDocument();
    expect(screen.queryByTestId("activity-map")).not.toBeInTheDocument();
  });

  // An indoor ride in a virtual world this service knows is still indoors, but
  // it has a map of its own: the world's artwork with its line over it.
  it("draws a Zwift ride in a world it knows, rather than saying there is no map", () => {
    show({
      bbox: [165.8, -10.8, 165.85, -10.75],
      coordinates: [
        [165.8, -10.8],
        [165.82, -10.78],
        [165.84, -10.76],
      ],
      state: "indoor",
      world: {
        id: 9,
        name: "Makuri Islands",
        mapUrl: "/v1/zwift/worlds/9/map",
        bounds: { north: -10.73746, west: 165.76591, south: -10.85234, east: 165.88222 },
        imageQuarterTurns: 3,
      },
    });

    expect(screen.getByTestId("activity-map")).toBeInTheDocument();
    expect(
      screen.queryByText("This ride was recorded indoors, so there is no map."),
    ).not.toBeInTheDocument();
  });

  // A MyWhoosh ride has no world map, but its graphs hang on its line.
  it("draws a virtual ride without a world, with its graphs", () => {
    show({
      bbox: [55.1, 24.1, 55.12, 24.12],
      coordinates: [
        [55.1, 24.1, 10],
        [55.11, 24.11, 30],
        [55.12, 24.12, 20],
      ],
      state: "indoor",
    });

    expect(screen.getByTestId("activity-map")).toBeInTheDocument();
    expect(drawn.virtual).toBe(true);
    expect(screen.getByRole("heading", { name: "Profile" })).toBeInTheDocument();
  });

  it("requests no track for a non-integer activity id", () => {
    const fetchMock = vi.fn(
      async (_input: RequestInfo | URL) => new Response(null, { status: 500 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    show(null, "7.5");

    expect(fetchMock.mock.calls.some((call) => String(call[0]).includes("track"))).toBe(false);
    expect(screen.getByText("No recorded track was stored for this ride.")).toBeInTheDocument();
  });
  // A Zwift id exceeds 2^53, the range a JS number survives exactly: routing
  // it through Number() at any point rounds the digits before the request is
  // built, and the track then names a ride that does not exist.
  it("requests the track by the ride's exact digit string, above 2^53", async () => {
    const bigID = "1972687436517507104";
    const fetchMock = vi.fn(
      async (_input: RequestInfo | URL) =>
        new Response(
          JSON.stringify({
            data: { type: "Feature", geometry: null, properties: { state: "pending" } },
          }),
          { status: 200 },
        ),
    );
    vi.stubGlobal("fetch", fetchMock);
    show(null, bigID, undefined, { ...RIDE, id: bigID });

    await waitFor(() =>
      expect(fetchMock.mock.calls.map((call) => String(call[0]))).toContain(
        `/v1/activities/${bigID}/track`,
      ),
    );
  });

  it("names the route a ride was matched to and links back to it", () => {
    show(track(), RIDE.id, undefined, matchedRide(), [], [LIBRARY_ROUTE]);

    const link = screen.getByRole("link", { name: "Alpine loop — Descent" });
    expect(link).toHaveAttribute("href", "/routes/veloplanner/12/2");
    expect(screen.queryByText(/of the route/)).not.toBeInTheDocument();
  });

  it("says how much of the route a partial lap covered", () => {
    show(track(), RIDE.id, undefined, matchedRide(0.94), [], [LIBRARY_ROUTE]);

    expect(screen.getByText("94% of the route")).toBeInTheDocument();
  });

  it("names no route for a ride matched to none", () => {
    show(track(), RIDE.id, undefined, RIDE, [], []);

    expect(screen.queryByRole("link", { name: "Alpine loop — Descent" })).not.toBeInTheDocument();
  });

  it("enlarges the map box on the expand toggle and shrinks it back on the next press", async () => {
    const user = userEvent.setup();
    show();

    const box = screen.getByTestId("activity-map").parentElement;
    expect(box).toHaveClass("h-[28rem]");

    await user.click(screen.getByRole("button", { name: "Expand map" }));
    expect(box).toHaveClass("h-[75vh]");

    await user.click(screen.getByRole("button", { name: "Collapse map" }));
    expect(box).toHaveClass("h-[28rem]");
  });

  it("collapses the enlarged map on Escape", async () => {
    const user = userEvent.setup();
    show();

    await user.click(screen.getByRole("button", { name: "Expand map" }));
    expect(screen.getByTestId("activity-map").parentElement).toHaveClass("h-[75vh]");

    await user.keyboard("{Escape}");

    expect(screen.getByTestId("activity-map").parentElement).toHaveClass("h-[28rem]");
    expect(screen.getByRole("button", { name: "Expand map" })).toBeInTheDocument();
  });
});

describe("create plan from this ride", () => {
  const BUTTON = "Create plan from this ride";

  it("offers the button to an admin with planning on and an outdoor track", () => {
    show(track(), RIDE.id, undefined, RIDE, [], [], [], undefined, true, true);

    expect(screen.getByRole("button", { name: BUTTON })).toBeInTheDocument();
  });

  it("withholds the button until the ride itself has loaded", () => {
    show(track(), "987654321", undefined, RIDE, [], [], [], undefined, true, true);

    expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
  });

  it("withholds the button when planning is off", () => {
    show(track(), RIDE.id, undefined, RIDE, [], [], [], undefined, true, false);

    expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
  });

  it("withholds the button from a rider", () => {
    show(track(), RIDE.id, undefined, RIDE, [], [], [], undefined, false, true);

    expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
  });

  it("withholds the button for a ride recorded indoors", () => {
    show(track(), RIDE.id, undefined, { ...RIDE, indoor: true }, [], [], [], undefined, true, true);

    expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
  });

  // Still no ground to plan over, even though this one carries a line: it is
  // drawn against a virtual world's own artwork, not against real roads.
  it("withholds the button for a ride drawn over a known virtual world", () => {
    show(
      {
        bbox: [165.8, -10.8, 165.85, -10.75],
        coordinates: [
          [165.8, -10.8],
          [165.82, -10.78],
          [165.84, -10.76],
        ],
        state: "indoor",
        world: {
          id: 9,
          name: "Makuri Islands",
          mapUrl: "/v1/zwift/worlds/9/map",
          bounds: { north: -10.73746, west: 165.76591, south: -10.85234, east: 165.88222 },
          imageQuarterTurns: 3,
        },
      },
      RIDE.id,
      undefined,
      RIDE,
      [],
      [],
      [],
      undefined,
      true,
      true,
    );

    expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
  });

  it("seeds a plan from the ride's cleaned track and navigates to the planner", async () => {
    const user = userEvent.setup();
    show(track(), RIDE.id, undefined, RIDE, [], [], [], undefined, true, true);

    await user.click(screen.getByRole("button", { name: BUTTON }));

    const state = JSON.parse(
      screen.getByTestId("activity-page-location-state").textContent ?? "null",
    );
    expect(isPlannerSeed(state)).toBe(true);
    expect(state.trace).toBeDefined();
  });
});
