import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { MemoryRouter } from "react-router";
import {
  activitiesQuery,
  apiTokensQuery,
  regionBordersQuery,
  riderProfileQuery,
  routeGeometryQuery,
  routesQuery,
  settingsQuery,
  statusQuery,
  syncRunsQueryKey,
  taskRunsQueryKey,
  tasksQuery,
  weatherQuery,
  webUIConfigQuery,
} from "../api/queries";
import type {
  Activity,
  ActivityRouteMatch,
  ApiToken,
  BoundingBox,
  RiderProfile,
  Route,
  RouteGeometry,
  Settings,
  Status,
  SyncRun,
  TaskList,
  TaskRun,
  WebUIConfig,
} from "../api/types";
import { HOME_REGIONS } from "../features/settings/regions/model";
import type { Climb } from "../lib/climbs";
import type { ForecastSample } from "../lib/forecastSamples";
import { buildProfile, gradientShares } from "../lib/profile";
import type { SurfaceSummary } from "../lib/surface";
import { seedQuery } from "../test/seedQuery";

export const coordinates = Array.from({ length: 40 }, (_, index): [number, number, number] => [
  8 + index * 0.001,
  49 + index * 0.0005,
  100 + index * 5,
]);

export const route: Route = {
  provider: "veloplanner",
  sourceRouteId: 12,
  stageOrder: 2,
  title: "Alpine loop — Descent",
  sourceRouteName: "Alpine loop",
  routeName: "Descent",
  sourceRevision: "2026-08-17",
  contentHash: "storybook",
  distanceMetres: 42_500,
  ascentMetres: 620,
  descentMetres: 540,
  maxGradientPercent: 11.4,
  pointCount: coordinates.length,
  movingSeconds: 6_420,
  validation: { biasPercent: -1.2, maePercent: 6.8, p90Percent: 14.1, evaluatedRides: 42 },
};

/** A whole, forward lap of the route above, which the ride fixtures vary from. */
const routeMatch: ActivityRouteMatch = {
  provider: route.provider,
  sourceRouteId: route.sourceRouteId,
  stageOrder: route.stageOrder,
  routeCoverage: 1,
  rideCoverage: 0.98,
  direction: "forward",
};

/** The box every coordinate above fits inside, for the entry-page story's geometry. */
const [firstLon, firstLat] = coordinates[0] ?? [8, 49, 100];
export const routeBoundingBox: BoundingBox = coordinates.reduce<BoundingBox>(
  ([minLon, minLat, maxLon, maxLat], [lon, lat]) => [
    Math.min(minLon, lon),
    Math.min(minLat, lat),
    Math.max(maxLon, lon),
    Math.max(maxLat, lat),
  ],
  [firstLon, firstLat, firstLon, firstLat],
);

/** `route`'s own geometry, seeded for stories that render the map that fetches it. */
export const routeGeometryFixture: RouteGeometry = { bbox: routeBoundingBox, coordinates };

export const profile = buildProfile(coordinates);
export const bands = gradientShares(coordinates);
/**
 * Tomorrow morning at seven, by the clock the stories actually run under.
 *
 * The picker and the forecast judge a departure against the real clock — a
 * day in the past is refused, a horizon is sixteen days out — so a fixture
 * pinned to a calendar date drifts out of the window and the stories start
 * showing refusals instead of forecasts. Tomorrow is always inside it.
 */
export const rideStart: Date = (() => {
  const morning = new Date();
  morning.setDate(morning.getDate() + 1);
  morning.setHours(7, 0, 0, 0);

  return morning;
})();

/** Minutes after the ride starts, as a Date. */
function intoRide(minutes: number): Date {
  return new Date(rideStart.getTime() + minutes * 60_000);
}

export const weatherSamples: ForecastSample[] = [
  {
    position: coordinates[0] ?? [8, 49, 100],
    distanceMetres: 0,
    arrivalAt: intoRide(0),
  },
  {
    position: coordinates[20] ?? [8.02, 49.01, 200],
    distanceMetres: 1_500,
    arrivalAt: intoRide(45),
  },
  {
    position: coordinates[39] ?? [8.039, 49.0195, 295],
    distanceMetres: 3_000,
    arrivalAt: intoRide(90),
  },
];
export const surface: SurfaceSummary = {
  bands: [
    { kind: "asphalt", startMetres: 0, endMetres: 1_500 },
    { kind: "gravel", startMetres: 1_500, endMetres: 3_000 },
  ],
  shares: [
    { kind: "asphalt", metres: 1_500, share: 0.5 },
    { kind: "gravel", metres: 1_500, share: 0.5 },
  ],
  totalMetres: 3_000,
};
export const climbs: Climb[] = [
  {
    startMetres: 1_200,
    endMetres: 1_800,
    distanceMetres: 600,
    ascentMetres: 54,
    attempts: [
      { activityId: "1", riddenAt: "2026-07-01T06:00:00Z", seconds: 760, vamMetresPerHour: 256 },
      { activityId: "2", riddenAt: "2026-08-01T06:00:00Z", seconds: 785, vamMetresPerHour: 248 },
    ],
    averageGradePercent: 9,
    maxGradePercent: 11.4,
  },
];

export const status: Status = {
  ready: true,
  converged: false,
  build: { revision: "0123456789abcdef0123456789abcdef01234567" },
  targets: [
    {
      id: "rider-a",
      authorisation: "authorized",
      convergence: "current",
      routes: { current: 4, pending: 0, withheld: 0 },
    },
    {
      id: "rider-b",
      authorisation: "authorized",
      convergence: "lagging",
      routes: { current: 2, pending: 2, withheld: 0 },
    },
  ],
  sync: {
    state: "idle",
    lastCompletedAt: "2026-08-18T06:30:00Z",
    sourceRoutes: 4,
    created: 0,
    updated: 2,
    deleted: 0,
    phases: {
      source: {
        lastCompletedAt: "2026-08-18T06:15:00Z",
        lastResult: "succeeded",
        sourceRoutes: 4,
        created: 0,
        updated: 0,
        deleted: 0,
      },
      targets: {
        lastCompletedAt: "2026-08-18T06:30:00Z",
        lastResult: "succeeded",
        sourceRoutes: 0,
        created: 0,
        updated: 2,
        deleted: 0,
      },
    },
    surface: { classified: 4, total: 4, incomplete: 0, enrichmentFailures: 0 },
  },
};

export const runs: SyncRun[] = [
  {
    reference: "1a2b3c4d5e6f",
    phase: "targets",
    completedAt: "2026-08-18T06:30:00Z",
    result: "succeeded",
    sourceRoutes: 0,
    created: 0,
    updated: 2,
    deleted: 0,
  },
  {
    reference: "f6e5d4c3b2a1",
    phase: "source",
    completedAt: "2026-08-18T06:15:00Z",
    result: "succeeded",
    sourceRoutes: 4,
    created: 0,
    updated: 0,
    deleted: 0,
  },
];

/** What the service is set to, as the settings form reads it back. */
export const settings: Settings = {
  timezone: "Europe/Berlin",
  alerts: [
    { task: "sync:source", alert: "source", enabled: true, decided: false },
    { task: "sync:target", alert: "destination", enabled: false, decided: true },
    { task: "surface:index", alert: "build", enabled: true, decided: false },
  ],
  features: { planner: true, rides: true },
  sync: {
    allowEmptySourceDeletion: false,
    staleAfterSeconds: 26 * 3600,
    initialDelaySeconds: 60,
  },
  notifications: {
    enabled: true,
    pushoverBaseUrl: "https://api.pushover.net",
  },
  basemaps: [{ name: "Streets", styleUrl: "https://tiles.example.test/streets.json" }],
  surface: { regions: ["europe/germany"], rebuildIntervalSeconds: 7 * 24 * 3600 },
  wahoo: {
    apiBaseUrl: "https://api.wahooligan.com",
    oauthBaseUrl: "https://api.wahooligan.com",
    clientId: "wahoo-client-id",
  },
  sources: [{ provider: "veloplanner", baseUrl: "https://veloplanner.com", syncToWahoo: true }],
  rideModel: {
    secondsPerKm: 145.36,
    secondsPerAscentM: 3.22,
    source: "calibrated",
    calibrationCutoff: "2025-08-01",
    evaluatedRides: 42,
  },
  // A configured deployment: every credential stored, and nothing outstanding.
  secretsSet: {
    "wahoo.client_secret": true,
    "wahoo.webhook_token": true,
    "veloplanner.email": true,
    "veloplanner.password": true,
    "komoot.email": false,
    "komoot.password": false,
    "notifications.pushover.application_token": true,
    "notifications.pushover.user_key": true,
  },
  missing: [],
};

const config: WebUIConfig = {
  basemaps: [
    {
      name: "Streets",
      styleUrl: "https://tiles.openfreemap.org/styles/bright",
      darkCartography: false,
    },
  ],
  sourceBaseUrls: { veloplanner: "https://veloplanner.com" },
  timezone: "Europe/Berlin",
  // The signed-in identity as every page reads it. Sessions are this service's
  // own now, so there is no external sign-out URL to carry alongside it.
  identity: { display: "rider@example.test", admin: false },
};

/** What this build registers, as the sync and tasks pages read it. */
export const tasks: TaskList = {
  tasks: [
    { name: "sync:source", scheduled: true, enabled: true, running: 0, intervalSeconds: 3600 },
    { name: "sync:target", scheduled: true, enabled: false, running: 0, intervalSeconds: 21600 },
    { name: "sync:clear", scheduled: false, enabled: true, running: 0 },
    { name: "surface:annotate", scheduled: false, enabled: true, running: 0 },
    { name: "ridemodel:predict", scheduled: false, enabled: true, running: 0 },
    { name: "surface:index", scheduled: true, enabled: true, running: 0, intervalSeconds: 604800 },
  ],
};

/** What the tasks page's history reads, over every task. */
export const taskRuns: TaskRun[] = [
  {
    task: "sync:source",
    trigger: "schedule",
    startedAt: "2026-08-18T06:14:58Z",
    finishedAt: "2026-08-18T06:15:00Z",
    outcome: "succeeded",
    reference: "2a3b4c5d6e7f",
  },
  {
    task: "sync:clear",
    argument: "rider-b",
    trigger: "manual",
    startedAt: "2026-08-17T09:00:00Z",
    finishedAt: "2026-08-17T09:00:02Z",
    outcome: "skipped",
    detail: "resource_held",
    reference: "8f7e6d5c4b3a",
  },
];

/**
 * Invented rides, spread back over four months so the week and month views
 * both have something to show and a gap to leave empty.
 */
export const activities: Activity[] = [3, 10, 17, 24, 52, 59, 66, 120].map((daysAgo, index) => {
  const startedAt = new Date();
  startedAt.setDate(startedAt.getDate() - daysAgo);
  startedAt.setHours(9, 0, 0, 0);

  return {
    id: String(1000 + index),
    startedAt: startedAt.toISOString(),
    distanceMetres: 35_000 + index * 8_000,
    movingSeconds: 4_800 + index * 900,
    elapsedSeconds: 5_400 + index * 900,
    ascentMetres: 280 + index * 120,
    typeId: 40,
    locationId: 0,
    indoor: false,
    // The second ride is Zwift's, so a page listing every ride shows the badge.
    provider: index === 1 ? "zwift" : "wahoo",
    // Two rides were on the library route, so the ride list names it.
    ...(index === 2 || index === 4 ? { routeMatch } : {}),
  };
});

/**
 * A rider who has entered their heart rate and both masses but neither power
 * number nor a threshold heart rate, and whose rides suggest all three fields
 * that carry a suggestion — so an offered figure beside an entered one and
 * beside an empty box are all visible at once.
 */
export const riderProfile: RiderProfile = {
  profile: { maxHeartRateBpm: 188, riderMassKg: 74.5, bikeMassKg: 8.4 },
  suggestions: {
    maxHeartRateBpm: 183,
    thresholdHeartRateBpm: 168,
    functionalThresholdPowerWatts: 261,
  },
  zwift: { emailSet: false, passwordSet: false, signInRefused: false },
  mywhoosh: { emailSet: false, passwordSet: false },
  wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
};

export const apiTokens: ApiToken[] = [
  {
    id: 2,
    name: "Route planning",
    owner: "admin@example.test",
    writable: true,
    createdAt: "2026-07-20T08:00:00Z",
    expiresAt: "2026-08-19T08:00:00Z",
    lastUsedAt: "2026-07-24T06:12:00Z",
  },
  {
    id: 1,
    name: "Debugging",
    owner: "admin@example.test",
    writable: false,
    createdAt: "2026-07-18T08:00:00Z",
  },
];

export function StoryProviders({
  children,
  path,
  admin = false,
}: {
  children: ReactNode;
  /** The address the story opens at; the router's default when absent. */
  path?: string;
  /** Whether the signed-in rider is an admin. */
  admin?: boolean;
}) {
  const [client] = useState(() => {
    const next = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(next, statusQuery().queryKey, status);
    seedQuery(next, tasksQuery().queryKey, tasks);
    seedQuery(next, webUIConfigQuery().queryKey, {
      ...config,
      identity: { ...config.identity, admin },
    });
    seedQuery(next, settingsQuery().queryKey, settings);
    seedQuery(next, regionBordersQuery(HOME_REGIONS).queryKey, { borders: [] });
    seedQuery(next, apiTokensQuery().queryKey, { tokens: apiTokens });
    seedQuery(next, riderProfileQuery().queryKey, riderProfile);
    seedQuery(next, routesQuery().queryKey, [route]);
    seedQuery(next, activitiesQuery().queryKey, activities);
    seedQuery(
      next,
      routeGeometryQuery(route.provider, route.sourceRouteId, route.stageOrder).queryKey,
      routeGeometryFixture,
    );
    seedQuery(next, syncRunsQueryKey(), {
      pages: [{ runs }],
      pageParams: [undefined],
    });
    seedQuery(next, taskRunsQueryKey(), {
      pages: [{ runs: taskRuns }],
      pageParams: [undefined],
    });
    seedQuery(next, weatherQuery(weatherSamples).queryKey, {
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

    return next;
  });

  return (
    <QueryClientProvider client={client}>
      <MemoryRouter {...(path ? { initialEntries: [path] } : {})}>{children}</MemoryRouter>
    </QueryClientProvider>
  );
}

/**
 * Replaces one global for the length of a story, and hands back the undo.
 *
 * `vi.stubGlobal` does the same thing, but it comes from Vitest's runtime,
 * which exists only under the test runner. These stories are also read in the
 * Storybook dev server, where reaching for it renders the story as an error
 * instead — so the stub is done here, against nothing but the platform.
 *
 * The undo puts back the original descriptor rather than the original value.
 * `localStorage` is a getter-only accessor on the window, so assigning to it
 * does nothing at all, and restoring it as a plain value would leave a frozen
 * copy of whatever the getter returned once — writable, where the real one is
 * not. A name with no own property to begin with is deleted rather than
 * restored, so nothing on the prototype stays shadowed.
 */
export function stubGlobal(name: string, value: unknown): () => void {
  const target = globalThis as unknown as Record<string, unknown>;
  const original = Object.getOwnPropertyDescriptor(target, name);
  Object.defineProperty(target, name, { value, configurable: true, writable: true });

  return () => {
    if (original) {
      Object.defineProperty(target, name, original);

      return;
    }
    delete target[name];
  };
}

/**
 * Answers the story's `fetch` for as long as the story is on screen.
 *
 * Stubbed while rendering rather than from an effect: the components below ask
 * for their data as they mount, which is before any effect of this one runs,
 * and well before a play function does. Undone on unmount rather than at the
 * end of `play`, which is not a promise that the global is ever put back — a
 * play function that never runs, or is abandoned when the reader moves to
 * another story, would leave every story after it fetching through this.
 *
 * The stub is also taken once per mount, not once per render: `stubGlobal`
 * captures whatever it replaces, and calling it twice would capture the first
 * stub as the thing to restore.
 */
export function StubbedFetch({
  respond,
  children,
}: {
  respond: typeof fetch;
  children: ReactNode;
}) {
  const restore = useRef<(() => void) | null>(null);
  if (!restore.current) {
    restore.current = stubGlobal("fetch", respond);
  }

  useEffect(
    () => () => {
      restore.current?.();
      restore.current = null;
    },
    [],
  );

  return <>{children}</>;
}

/**
 * Three laps of the route above: one whole and quickest, one whole and slower,
 * one that skipped part of it and so competes for no best.
 */
export const riddenRides: Activity[] = [
  {
    id: "31",
    startedAt: "2026-08-26T07:10:00Z",
    distanceMetres: 42_500,
    movingSeconds: 6_180,
    elapsedSeconds: 6_900,
    ascentMetres: 620,
    typeId: 40,
    locationId: 0,
    indoor: false,
    provider: "wahoo",
    routeMatch: { ...routeMatch, routeCoverage: 0.94, direction: "reverse" },
    weather: {
      temperatureMinCelsius: 12.4,
      temperatureMaxCelsius: 19.8,
      windSpeedKmh: 21,
      precipitationMillimetres: 1.8,
      weatherCode: 61,
    },
  },
  {
    id: "22",
    startedAt: "2026-07-14T06:40:00Z",
    distanceMetres: 42_500,
    movingSeconds: 5_760,
    elapsedSeconds: 6_300,
    ascentMetres: 620,
    typeId: 40,
    locationId: 0,
    indoor: false,
    provider: "wahoo",
    routeMatch,
    weather: {
      temperatureMinCelsius: 18.1,
      temperatureMaxCelsius: 27.5,
      windSpeedKmh: 9,
      precipitationMillimetres: 0,
      weatherCode: 1,
    },
  },
  {
    id: "9",
    startedAt: "2026-05-02T08:05:00Z",
    distanceMetres: 42_500,
    movingSeconds: 6_540,
    elapsedSeconds: 7_200,
    ascentMetres: 620,
    typeId: 40,
    locationId: 0,
    indoor: false,
    provider: "wahoo",
    routeMatch,
  },
];
