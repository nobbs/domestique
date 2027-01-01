/**
 * One recorded ride: the four figures that decide it set large beside the map,
 * then the terrain with the weather laid under it, the effort, and the ride's
 * attempts at its route's sustained climbs. The summary is read from the same
 * activities query the list uses, so arriving from the list costs only the
 * track request; a direct link fetches both.
 */

import { IconMountain, IconRoute } from "@tabler/icons-react";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import {
  activitySplitsQuery,
  activityTrackQuery,
  routeClimbsQuery,
  routesQuery,
  webUIConfigQuery,
} from "../../api/queries";
import type { Activity, ActivityTrackState, Route } from "../../api/types";
import { routeKey } from "../../api/types";
import { Button } from "../../components/Button";
import { PageShell } from "../../components/Layout";
import { PanelHeading } from "../../components/PanelHeading";
import { Skeleton } from "../../components/ui/skeleton";
import { formatTimestamp } from "../../lib/format";
import { useAdmin } from "../../lib/identity";
import type { DistanceWindow } from "../../lib/profile";
import {
  buildActivityProfile,
  buildWindowedActivityProfile,
  coordinateRange,
  rangeBounds,
  sampleIndexAt,
} from "../../lib/profile";
import { useEscapeKey } from "../../lib/useEscapeKey";
import { conditionsSentence } from "../../lib/weather";
import { plannerSeedFrom, rideTraceCoordinates } from "../plan/planner";
import { ElevationProfile } from "../routes/ElevationProfile";
import { ActivityMap } from "./ActivityMap";
import { RideAnalysis } from "./RideAnalysis";
import { RideClimbs } from "./RideClimbs";
import { RideConditions, stepStarts } from "./RideConditions";
import { RideFigures } from "./RideFigures";
import { offeredSeries, type RideSeriesKey, SeriesChips, useRideSeries } from "./RideSeries";
import { TrainingLoad } from "./TrainingLoad";
import { useActivities } from "./useActivities";

export function ActivityPage() {
  const { activityId } = useParams();
  // Only a run of digits names an activity; anything else (a decimal, "NaN",
  // stray text) must never reach the track endpoint as a path segment. Kept as
  // a string throughout: a Zwift id exceeds 2^53, the range a JS number
  // survives exactly.
  const id = activityId && /^\d+$/.test(activityId) ? activityId : null;
  const { activities } = useActivities();
  const ride = activities.find((activity) => activity.id === id);
  const track = useQuery({ ...activityTrackQuery(id ?? ""), enabled: id !== null });
  // Kept for RideConditions' own stepStarts below, which places a weather
  // sample by moving time rather than elapsed time; the panel it once fed,
  // "By the kilometre", is gone in favour of RideClimbs.
  const splits = useQuery({ ...activitySplitsQuery(id ?? ""), enabled: id !== null });
  const routeMatch = ride?.routeMatch;
  // The listing is only worth a request once there is a route to name in it.
  const matchedRoutes = useQuery({ ...routesQuery(), enabled: routeMatch !== undefined });
  const matchedRoute = routeMatch
    ? matchedRoutes.data?.find((held) => routeKey(held) === routeKey(routeMatch))
    : undefined;
  const routeClimbs = useQuery({
    ...routeClimbsQuery(
      routeMatch?.provider ?? "",
      routeMatch?.sourceRouteId ?? 0,
      routeMatch?.stageOrder ?? 0,
    ),
    enabled: routeMatch !== undefined,
  });
  const coordinates = useMemo(() => track.data?.coordinates ?? [], [track.data]);
  const profile = useMemo(() => buildActivityProfile(coordinates), [coordinates]);
  const [activeMetres, setActiveMetres] = useState<number | null>(null);
  const [zoomWindow, setZoomWindow] = useState<DistanceWindow | null>(null);
  // Rebuilt from the original coordinates rather than from the last window, so
  // zooming inside a zoom compounds no rounding error and needs no stack.
  const windowed = useMemo(
    () => (zoomWindow ? buildWindowedActivityProfile(coordinates, zoomWindow) : null),
    [coordinates, zoomWindow],
  );
  // A window that built nothing is a slip, not a view: the map must not dim
  // around a stretch the chart is not showing.
  const shownProfile = windowed ?? profile;
  // The profile's own bounds, not the request that built it: a drag near
  // either end is widened against the whole track and then slid to fit the
  // altitude axis, so what `windowed` actually shows can differ from what was
  // asked for. Every other reader of the window — the map's bounds, its dimmed
  // halo — has to agree with the chart rather than with the request.
  //
  // Memoised on `windowed` itself, which is already stable across a render
  // that moved only the cursor: a fresh object here every render would carry
  // that instability into `windowBounds` below and into `RouteOverlay`'s own
  // window-keyed memoisation, costing both a full coordinate scan on every
  // hover while zoomed.
  const shownWindow = useMemo(
    () => (windowed ? { startMetres: windowed.startMetres, endMetres: windowed.endMetres } : null),
    [windowed],
  );
  // The position was chosen against the view being left, so it goes with it.
  const onZoomChange = useCallback((next: DistanceWindow | null) => {
    setZoomWindow(next);
    setActiveMetres(null);
  }, []);
  const windowBounds = useMemo(() => {
    const range = shownWindow
      ? coordinateRange(coordinates, shownWindow.startMetres, shownWindow.endMetres)
      : null;

    return range ? rangeBounds(coordinates, range) : null;
  }, [coordinates, shownWindow]);
  const [mapExpanded, setMapExpanded] = useState(false);
  useEscapeKey(mapExpanded, () => setMapExpanded(false));
  const [shown, setShown] = useState<ReadonlySet<RideSeriesKey>>(() => new Set());
  const offered = useMemo(() => offeredSeries(track.data), [track.data]);
  // What was turned on outlives a move to another ride, which may not hold it.
  const wanted = useMemo(() => new Set(offered.filter((key) => shown.has(key))), [offered, shown]);
  const { drawn, states } = useRideSeries(
    id,
    wanted,
    coordinates,
    shownProfile,
    track.data?.estimatedPowerWatts,
  );
  const title = ride ? formatTimestamp(ride.startedAt) : "Activity";
  const toggle = useCallback((series: RideSeriesKey) => {
    setShown((current) => {
      const next = new Set(current);
      if (!next.delete(series)) {
        next.add(series);
      }

      return next;
    });
  }, []);
  // Which sample the shared cursor is on, so a chip can say what its series
  // read there. The profile's samples are evenly spaced across its own stretch.
  const activeIndex = useMemo(
    () =>
      shownProfile && activeMetres !== null ? sampleIndexAt(shownProfile, activeMetres) : null,
    [shownProfile, activeMetres],
  );
  const weather = track.data?.weather;
  // The strip shares the profile's axis where there is one, and the listed
  // distance — which the splits add up to — where there is not.
  const stripMetres = profile?.totalDistanceMetres ?? ride?.distanceMetres ?? 0;
  // Not until the splits have answered: placed by elapsed time first and by
  // the splits a moment later, the strip would jump.
  const starts = useMemo(
    () =>
      weather && ride && !splits.isPending
        ? stepStarts(
            weather,
            ride.startedAt,
            ride.elapsedSeconds,
            stripMetres,
            splits.data?.splits ?? [],
          )
        : [],
    [weather, ride, stripMetres, splits.isPending, splits.data],
  );
  const drawable = !track.isError && !!track.data?.bbox && coordinates.length >= 2;
  const navigate = useNavigate();
  const config = useQuery(webUIConfigQuery());
  const admin = useAdmin();
  const outdoor = !track.data?.world && !ride?.indoor;
  const canPlanFromRide =
    !!config.data?.planning && admin && ride !== undefined && coordinates.length >= 2 && outdoor;
  // Computed only on demand: a ride's raw track can hold tens of thousands of
  // points, too many to clean on every render.
  const planFromRide = useCallback(() => {
    if (!ride) {
      return;
    }
    const name = matchedRoute?.title ?? formatTimestamp(ride.startedAt);
    const seed = plannerSeedFrom(name, rideTraceCoordinates(coordinates));
    if (seed) {
      navigate("/plan", { state: seed });
    }
  }, [ride, matchedRoute, coordinates, navigate]);

  return (
    <PageShell>
      <div className="mx-auto flex w-full max-w-[1400px] flex-col gap-4">
        <div className="grid gap-4 rounded-2xl bg-[var(--panel)] p-5 shadow-[var(--shadow)]">
          <div className="flex items-start justify-between gap-3">
            <RideHeader ride={ride} route={matchedRoute} />
            {canPlanFromRide ? (
              <Button
                variant="outline"
                icon={<IconRoute stroke={1.8} />}
                className="shrink-0"
                onClick={planFromRide}
              >
                Create plan from this ride
              </Button>
            ) : null}
          </div>
          <RideFigures ride={ride} />
        </div>
        <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
          <div className="flex min-w-0 flex-col gap-4">
            {id === null ? (
              <p className="text-[var(--ink-2)] text-sm">{absenceMessage(undefined)}</p>
            ) : track.isPending ? (
              <Skeleton
                className="h-80 w-full"
                role="status"
                aria-label="Loading the recorded track"
              />
            ) : !drawable || !track.data?.bbox ? (
              <p className="text-[var(--ink-2)] text-sm">{absenceMessage(track.data?.state)}</p>
            ) : (
              <div
                className={
                  mapExpanded
                    ? "h-[75vh] overflow-hidden rounded-2xl border border-[var(--rule)] shadow-[var(--shadow)]"
                    : "h-[28rem] overflow-hidden rounded-2xl border border-[var(--rule)] shadow-[var(--shadow)]"
                }
              >
                <ActivityMap
                  coordinates={coordinates}
                  bounds={track.data.bbox}
                  world={track.data.world}
                  roads={track.data.roads}
                  virtual={track.data.state === "indoor"}
                  windowBounds={windowBounds}
                  profile={profile}
                  activeProfile={shownProfile}
                  activeMetres={activeMetres}
                  onActiveChange={setActiveMetres}
                  zoomWindow={shownWindow}
                  onZoomChange={onZoomChange}
                  expanded={mapExpanded}
                  onExpandedChange={setMapExpanded}
                />
              </div>
            )}
            {drawable && profile ? (
              <div className="flex flex-col gap-3 rounded-xl bg-[var(--panel)] p-4 shadow-[var(--shadow)]">
                <PanelHeading icon={<IconMountain size={18} stroke={1.8} />} title="Profile" />
                <ElevationProfile
                  profile={shownProfile}
                  title={title}
                  series={drawn}
                  activeMetres={activeMetres}
                  onActiveChange={setActiveMetres}
                  zoomWindow={shownWindow}
                  onZoomChange={onZoomChange}
                  size="tall"
                />
                <RideConditions steps={weather} starts={starts} totalMetres={stripMetres} />
                <SeriesChips
                  offered={offered}
                  states={states}
                  drawn={drawn}
                  activeIndex={activeIndex}
                  onToggle={toggle}
                />
              </div>
            ) : weather && weather.length > 0 && ride ? (
              <div className="rounded-xl bg-[var(--panel)] p-3 shadow-[var(--shadow)]">
                <RideConditions
                  steps={weather}
                  starts={starts}
                  totalMetres={stripMetres}
                  inset={false}
                />
              </div>
            ) : null}
            {id !== null ? <RideClimbs climbs={routeClimbs.data?.climbs} activityId={id} /> : null}
            <RideAnalysis ride={ride} />
          </div>
          <TrainingLoad ride={ride} />
        </div>
      </div>
    </PageShell>
  );
}

/** The library route this ride was ridden on. A ride the listing has no route
 * for names nothing, and a partial lap says how much of it it covered. */
/**
 * The card's header: the route the ride was a lap of, where the library
 * knows one, else the date; whichever is not the title goes beneath it with
 * the weather. The distance figure carries how much of the route was ridden.
 */
function RideHeader({ ride, route }: { ride: Activity | undefined; route: Route | undefined }) {
  const when = ride ? formatTimestamp(ride.startedAt) : "Activity";
  const weather = ride?.weather ? conditionsSentence(ride.weather) : null;
  const subline = [route ? when : null, weather].filter((part) => part !== null).join(" · ");

  return (
    <div className="min-w-0">
      <h1 className="truncate font-semibold text-lg leading-tight">
        {route ? (
          <Link
            className="hover:underline"
            to={`/routes/${route.provider}/${route.sourceRouteId}/${route.stageOrder}`}
          >
            {route.title}
          </Link>
        ) : (
          when
        )}
      </h1>
      {subline ? <p className="truncate text-[var(--ink-2)] text-sm">{subline}</p> : null}
    </div>
  );
}

/**
 * Why there is no line to draw, in the rider's own terms: a ride still waiting
 * on its samples is not the same as one that recorded too few to draw. A ride the
 * page holds no state for — not found, or never asked about — keeps the
 * general sentence.
 */
function absenceMessage(state: ActivityTrackState | undefined): string {
  switch (state) {
    case "pending":
      return "The ride's samples have not been read from Wahoo yet.";
    case "empty":
      return "This ride recorded too few positions to draw a line.";
    case "unreadable":
      return "The ride's recorded file could not be read.";
    case "indoor":
      return "This ride was recorded indoors, so there is no map.";
    default:
      return "No recorded track was stored for this ride.";
  }
}
