/** UI cache policy over Orval's generated operations and hooks. */
import type { InfiniteData } from "@tanstack/react-query";
import type { ForecastSample } from "../lib/forecastSamples";
import {
  type ActivityTrack as ActivityTrackFeature,
  type WebUIConfig as GeneratedWebUIConfig,
  type GetTaskRunsParams,
  getGetActivitiesQueryOptions,
  getGetActivityHeartRateDistributionQueryOptions,
  getGetActivitySeriesQueryOptions,
  getGetActivitySplitsQueryOptions,
  getGetActivityTrackQueryOptions,
  getGetFitnessQueryOptions,
  getGetRegionBordersQueryOptions,
  getGetRiderProfileQueryOptions,
  getGetRouteClimbsQueryOptions,
  getGetRouteGeometryQueryOptions,
  getGetRouteQueryOptions,
  getGetRoutesQueryOptions,
  getGetSettingsQueryOptions,
  getGetStatusQueryOptions,
  getGetSyncRunsInfiniteQueryKey,
  getGetTaskRunsInfiniteQueryKey,
  getGetWeatherQueryOptions,
  getGetWebUIConfigQueryOptions,
  getListApiTokensQueryOptions,
  getListTasksQueryOptions,
  useGetSyncRunsInfinite,
  useGetTaskRunsInfinite,
} from "./generated";
import {
  type Activity,
  type ActivityHeartRateDistribution,
  type ActivityList,
  type ActivitySeries,
  type ActivitySeriesName,
  type ActivitySplits,
  type ActivityTrack,
  type ApiTokenList,
  activityTrack,
  type Fitness,
  type GeoJSONFeature,
  type RegionBorders,
  type RiderProfile,
  type Route,
  type RouteClimbList,
  type RouteGeometry,
  routeGeometry,
  type Settings,
  type Status,
  type SyncRunPage,
  type TaskList,
  type TaskRunPage,
  type WeatherForecast,
  webUIConfig,
} from "./types";

const ACTIVE_POLL_MS = 2000;
/** Between runs: often enough that an open page notices a scheduled run and how it ended. */
const IDLE_POLL_MS = 60_000;
const HISTORY_PAGE_SIZE = 10;
const LOOKUP_PAGE_SIZE = 100;

/** Keeps generated response envelopes at the transport boundary. */
function payload<T>(value: { data: T } | T): T {
  if (value && typeof value === "object" && "data" in value) {
    return value.data;
  }

  return value;
}

export const routesQuery = () =>
  getGetRoutesQueryOptions({
    query: {
      select: (response) => {
        const routes = payload<{ routes: Route[] } | Route[]>(response);

        return Array.isArray(routes) ? routes : routes.routes;
      },
    },
  });

/**
 * The rider's own recorded activities, their whole history.
 *
 * Read by the Volume, list and ride pages alike: one fetch serves a whole
 * visit rather than one per page shown.
 */
export const activitiesQuery = () =>
  getGetActivitiesQueryOptions(undefined, {
    query: {
      select: (response) => {
        const list = payload<ActivityList | Activity[]>(response);

        return Array.isArray(list) ? list : list.activities;
      },
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * One ride's recorded track. Geometry-shaped and served on its own endpoint, so
 * it is asked for only where a ride is actually being looked at.
 */
export const activityTrackQuery = (id: string) =>
  getGetActivityTrackQueryOptions<ActivityTrack>(id, undefined, {
    query: {
      select: (response) => activityTrack(payload<ActivityTrackFeature>(response)),
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * One named series of a ride's samples, indexed with its track's coordinates.
 *
 * One request per series the rider actually asked to see: a ride can hold
 * twenty thousand samples, so fetching all five to draw none of them would cost
 * the page more than the track itself. A ride that recorded none of the series
 * answers not found, which is the "nothing to draw" the chips read.
 */
export const activitySeriesQuery = (id: string, series: ActivitySeriesName) =>
  getGetActivitySeriesQueryOptions(id, series, undefined, {
    query: {
      select: (response) => payload<ActivitySeries>(response),
      retry: false,
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * How long one ride held each whole heart rate. Asked for only when the rider
 * opens the distribution: the zones beside it already say most of what it does.
 */
export const activityHeartRateDistributionQuery = (id: string) =>
  getGetActivityHeartRateDistributionQueryOptions(id, undefined, {
    query: {
      select: (response) => payload<ActivityHeartRateDistribution>(response),
      retry: false,
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * One ride cut into kilometres. Cheap next to the track it sits beside — tens
 * of rows against tens of thousands of coordinates — so it is fetched with the
 * page rather than behind a chip.
 */
export const activitySplitsQuery = (id: string) =>
  getGetActivitySplitsQueryOptions(id, undefined, {
    query: {
      select: (response) => payload<ActivitySplits>(response),
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * The rider's fitness, fatigue and form over time.
 *
 * Held for a minute rather than for the session, unlike the page configuration:
 * it is a fold the service redoes on every read, and a rider who has just
 * finished a ride should not have to reload the page to see it land.
 */
export const fitnessQuery = (parameters?: { from?: string; to?: string }) =>
  getGetFitnessQueryOptions(parameters, {
    query: {
      select: (response) => payload<Fitness>(response),
      staleTime: 60 * 1000,
    },
  });

export const routeQuery = (provider: string, sourceRouteId: number, stageOrder: number) =>
  getGetRouteQueryOptions(provider, sourceRouteId, stageOrder, {
    query: {
      select: (response) => payload<Route>(response),
    },
  });

export const routeGeometryQuery = (provider: string, sourceRouteId: number, stageOrder: number) =>
  getGetRouteGeometryQueryOptions<RouteGeometry>(provider, sourceRouteId, stageOrder, {
    query: {
      select: (response) => routeGeometry(payload<GeoJSONFeature>(response) as GeoJSONFeature),
      staleTime: 5 * 60 * 1000,
    },
  });

/**
 * The route's climbs and the caller's own attempts at each. Read per route, on
 * whatever page shows them, for the reason the geometry is: it is the caller's
 * own history and never another rider's.
 */
export const routeClimbsQuery = (provider: string, sourceRouteId: number, stageOrder: number) =>
  getGetRouteClimbsQueryOptions(provider, sourceRouteId, stageOrder, undefined, {
    query: {
      select: (response) => payload<RouteClimbList>(response),
      staleTime: 5 * 60 * 1000,
    },
  });

/** Each registered task's schedule state, polled while any attempt is in flight. */
export const tasksQuery = () =>
  getListTasksQueryOptions({
    query: {
      select: (response) => payload<TaskList>(response),
      refetchInterval: (query) => {
        const tasks = query.state.data && payload<TaskList>(query.state.data).tasks;

        return tasks?.some((task) => task.running > 0) ? ACTIVE_POLL_MS : false;
      },
    },
  });

export const statusQuery = () =>
  getGetStatusQueryOptions({
    query: {
      select: (response) => payload<Status>(response),
      refetchInterval: (query) => {
        if (!query.state.data) {
          return false;
        }

        return payload<Status>(query.state.data)?.sync?.active ? ACTIVE_POLL_MS : IDLE_POLL_MS;
      },
    },
  });

/**
 * The settings the service holds, which an operator edits on this page.
 *
 * Not cached for the session the way the page's own configuration is: this one
 * is written from the same screen it is read on, and the answer to a write is
 * what the form shows next.
 */
export const settingsQuery = () =>
  getGetSettingsQueryOptions({
    query: {
      select: (response) => payload<Settings>(response),
    },
  });

/** The outlines of some regions, which only a new version of the service changes. */
export const regionBordersQuery = (regions: string[]) =>
  getGetRegionBordersQueryOptions(
    { region: regions },
    {
      query: {
        select: (response) => payload<RegionBorders>(response).borders,
        staleTime: Number.POSITIVE_INFINITY,
      },
    },
  );

/**
 * The signed-in rider's own parameters, and what their rides suggest. Answered
 * for the caller's own subject: it is never another rider's, so it is read on
 * whatever page shows it rather than cached for the session.
 */
export const riderProfileQuery = () =>
  getGetRiderProfileQueryOptions({
    query: {
      select: (response) => payload<RiderProfile>(response),
    },
  });

/** The live API tokens, never their values. */
export const apiTokensQuery = () =>
  getListApiTokensQueryOptions({
    query: {
      select: (response) => payload<ApiTokenList>(response),
    },
  });

export const webUIConfigQuery = () =>
  getGetWebUIConfigQueryOptions({
    query: {
      select: (response) => webUIConfig(payload<GeneratedWebUIConfig>(response)),
      staleTime: Number.POSITIVE_INFINITY,
    },
  });

function weatherParameters(samples: ForecastSample[]) {
  return {
    point: samples.map(({ position: [longitude, latitude], arrivalAt }) =>
      [latitude, longitude, arrivalAt.toISOString()].join(","),
    ),
  };
}

export const weatherQuery = (samples: ForecastSample[]) => {
  const parameters = weatherParameters(samples);

  return getGetWeatherQueryOptions(parameters, {
    query: {
      select: (response) => {
        const forecast = payload<WeatherForecast>(response) as WeatherForecast;
        if (forecast.points.length !== samples.length) {
          throw new Error(
            `weather returned ${forecast.points.length} points for ${samples.length} samples`,
          );
        }

        return forecast;
      },
      // Both match the endpoint's own max-age: stale alone still refetches once
      // the unobserved query has been collected after gcTime.
      staleTime: 15 * 60 * 1000,
      gcTime: 15 * 60 * 1000,
    },
  });
};

/** Uses Orval's generated cursor hook while keeping the UI's page sizes local. */
export function useSyncRuns(limit = HISTORY_PAGE_SIZE, enabled = true) {
  return useGetSyncRunsInfinite(
    { limit },
    {
      query: {
        enabled,
        initialPageParam: undefined,
        getNextPageParam: (page) => payload<SyncRunPage>(page).next,
        select: (data) =>
          ({
            pages: data.pages.map((page) => payload<SyncRunPage>(page) as SyncRunPage),
            pageParams: data.pageParams,
          }) as InfiniteData<SyncRunPage, string | undefined>,
      },
    },
  );
}

export const syncRunsQueryKey = (limit = HISTORY_PAGE_SIZE) =>
  getGetSyncRunsInfiniteQueryKey({ limit });

export function useSyncRunLookup(reference: string | null) {
  return useSyncRuns(LOOKUP_PAGE_SIZE, reference !== null);
}

/** `task` omitted rather than `undefined`: `exactOptionalPropertyTypes` treats the two differently. */
function taskRunsParams(task: string | undefined, limit: number): GetTaskRunsParams {
  return task === undefined ? { limit } : { task, limit };
}

/** Uses Orval's generated cursor hook while keeping the UI's page sizes local. */
export function useTaskRuns(task?: string, limit = HISTORY_PAGE_SIZE, enabled = true) {
  return useGetTaskRunsInfinite(taskRunsParams(task, limit), {
    query: {
      enabled,
      initialPageParam: undefined,
      getNextPageParam: (page) => payload<TaskRunPage>(page).next,
      select: (data) =>
        ({
          pages: data.pages.map((page) => payload<TaskRunPage>(page) as TaskRunPage),
          pageParams: data.pageParams,
        }) as InfiniteData<TaskRunPage, string | undefined>,
    },
  });
}

export const taskRunsQueryKey = (task?: string, limit = HISTORY_PAGE_SIZE) =>
  getGetTaskRunsInfiniteQueryKey(taskRunsParams(task, limit));

/** Every task-run page there is, whatever it is filtered or sized to. */
export const taskRunsQueryPrefix = () => getGetTaskRunsInfiniteQueryKey();

export { HISTORY_PAGE_SIZE, LOOKUP_PAGE_SIZE };
