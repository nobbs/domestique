import { Tabs } from "@base-ui/react/tabs";
import {
  IconArrowBackUp,
  IconArrowDownRight,
  IconArrowForwardUp,
  IconArrowsExchange,
  IconArrowUpRight,
  IconBan,
  IconClock,
  IconLayoutBottombarCollapse,
  IconMountain,
  IconRepeat,
  IconRoad,
  IconRoute,
  IconWalk,
} from "@tabler/icons-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { Layer, Marker, ScaleControl, Source } from "react-map-gl/maplibre";
import { useLocation, useNavigate, useParams } from "react-router";
import {
  getGetPlanDeliveryQueryKey,
  getGetPlanQueryKey,
  getListPlansQueryKey,
  snapPlace,
  useCreatePlan,
  useDeletePlan,
  useGetPlan,
  usePreviewPlanRoute,
  useReplacePlan,
} from "../../api/generated";
import {
  regionBordersQuery,
  routeClimbsQuery,
  routeGeometryQuery,
  routesQuery,
  settingsQuery,
  webUIConfigQuery,
} from "../../api/queries";
import { ApiError } from "../../api/request";
import type {
  BoundingBox,
  Plan,
  PlanRoutePreview,
  PlanTurn,
  PlanWindow,
  Position,
  SnappedPlace,
} from "../../api/types";
import { Button } from "../../components/Button";
import { Layout, PageShell } from "../../components/Layout";
import { BasemapPicker } from "../../components/map/BasemapPicker";
import { CartographyProvider } from "../../components/map/CartographyContext";
import { MapControls } from "../../components/map/MapControls";
import { MapViewport } from "../../components/map/MapViewport";
import { MapWidget } from "../../components/map/MapWidget";
import { SegmentedTrack, SegmentLabel, segmentClass } from "../../components/Segmented";
import { Alert, AlertDescription, AlertTitle } from "../../components/ui/alert";
import { ButtonGroup } from "../../components/ui/button-group";
import { basemapFor, useBasemapChoice, usePrefersDarkScheme } from "../../lib/basemap";
import { ROUTE_MAX_ZOOM } from "../../lib/cartography";
import { formatAscent, formatDistance, formatDuration } from "../../lib/format";
import { useLowViewport, useNarrowViewport } from "../../lib/mediaQuery";
import { groundSegments, steepnessEntries, surfaceEntries } from "../../lib/mix";
import {
  buildProfile,
  coordinateRange,
  gradientSharesBySign,
  rangeBounds,
} from "../../lib/profile";
import { insideRegions, regionsBox } from "../../lib/regions";
import { boxAround, LOCATION_ZOOM, useStartupLocation } from "../../lib/startupLocation";
import { type SurfaceSummary, summariseSurface } from "../../lib/surface";
import { resolvesDark, useThemeChoice } from "../../lib/theme";
import { useThemeColour } from "../../lib/themeColour";
import { useEscapeKey } from "../../lib/useEscapeKey";
import { cn } from "../../lib/utils";
import { ElevationProfile } from "../routes/ElevationProfile";
import { GroundRibbon } from "../routes/GroundRibbon";
import { RouteOverlay } from "../routes/RouteOverlay";
import { EngineBusy, type EngineBusyState } from "./EngineBusy";
import { OutsideShade, RefusedPoint } from "./OutsideRegions";
import { PlaceSearch } from "./PlaceSearch";
import {
  type HiddenRun,
  PlannerSidebar,
  type PlannerSidebarProps,
  WaypointMarker,
  waypointLabel,
} from "./PlannerSidebar";
import {
  borderlessNotice,
  canCloseLoop,
  deviationStretches,
  initialPlannerState,
  insertionIndex,
  isPlannerSeed,
  MAX_PLAN_WAYPOINTS,
  nextTraceStep,
  outsideNotice,
  type PlannerAvoid,
  type PlannerSeed,
  type PlannerState,
  type PlannerWaypoint,
  plannerReducer,
  RETRY_WAITS_MS,
  startTrace,
  summariseTrace,
  type TraceProgress,
  type TraceSummary,
  unwrapped,
} from "./planner";
import {
  changesFigures,
  type RouteChange,
  RouteProgressBar,
  routeChange,
  useRouteProgress,
} from "./RouteProgress";
import { provisionalLegs, RouteTransition, routedLegs, samePlace } from "./RouteTransition";
import { TraceFinished, type TracePause, TraceStatus } from "./TraceStatus";
import { TurnCamera, TurnCard, TurnsOnMap } from "./TurnPreview";

function positions(preview: PlanRoutePreview | null): Position[] {
  return (preview?.geometry.coordinates ?? []).flatMap(([longitude, latitude, elevation]) => {
    if (longitude === undefined || latitude === undefined) {
      return [];
    }

    return [
      elevation === undefined ? [longitude, latitude] : [longitude, latitude, elevation],
    ] as Position[];
  });
}

function previewFrom(plan: Plan): PlanRoutePreview {
  return {
    geometry: plan.geometry,
    distanceMetres: plan.distanceMetres,
    ascentMetres: plan.ascentMetres,
    ...(plan.descentMetres === undefined ? {} : { descentMetres: plan.descentMetres }),
    ...(plan.movingSeconds === undefined ? {} : { movingSeconds: plan.movingSeconds }),
    ...(plan.waypointProgress === undefined ? {} : { waypointProgress: plan.waypointProgress }),
    ...(plan.pushing === undefined ? {} : { pushing: plan.pushing }),
    ...(plan.outside === undefined ? {} : { outside: plan.outside }),
    ...(plan.surface === undefined ? {} : { surface: plan.surface }),
  };
}

/** How far a plan runs along ways a rider walks, in metres. */
function pushingMetres(preview: PlanRoutePreview | null): number {
  return (preview?.pushing ?? []).reduce(
    (total, window) => total + window.endMetres - window.startMetres,
    0,
  );
}

/**
 * The stretches a rider walks, dashed over the route so they read as footpath
 * whatever colour the ground under them paints the line.
 */
function PushingLine({ line, pushing }: { line: Position[]; pushing: PlanWindow[] }) {
  const data = useMemo(() => {
    const stretches = pushing.flatMap((window) => {
      const range = coordinateRange(line, window.startMetres, window.endMetres);
      return range ? [line.slice(range.startIndex, range.endIndex + 1)] : [];
    });

    return {
      type: "Feature" as const,
      properties: {},
      geometry: { type: "MultiLineString" as const, coordinates: stretches },
    };
  }, [line, pushing]);

  return (
    <Source id="plan-pushing" type="geojson" data={data}>
      <Layer
        id="plan-pushing-line"
        type="line"
        layout={{ "line-cap": "butt", "line-join": "round" }}
        paint={{ "line-color": "#ffffff", "line-width": 3, "line-dasharray": [0.8, 1.6] }}
      />
    </Source>
  );
}

/** Why the last preview failed, and whether for a waypoint outside the enabled regions. */
interface PreviewError {
  message: string;
  outside: boolean;
}

/** At the foot of a sideways phone's map, between the column's fold button and the map's controls. */
const SIDEWAYS_FOOT =
  "sideways:top-auto sideways:right-auto sideways:bottom-[calc(0.75rem+env(safe-area-inset-bottom))] sideways:left-[calc(2.25rem+var(--map-safe-left))] sideways:w-96 sideways:max-w-[calc(100%-5.5rem-var(--map-safe-left)-env(safe-area-inset-right))] sideways:translate-y-0";

/** Where a shown turn stands from the map's centre, in pixels, clear of its card. */
const TURN_OFFSET: Record<"cardBelow" | "cardAbove", [number, number]> = {
  cardBelow: [0, -40],
  cardAbove: [0, 80],
};

const NO_TURNS: readonly PlanTurn[] = [];

/** How long a trace waits between routing rounds. */
const TRACE_ROUND_MS = 1000;

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Could not route these waypoints.";
}

function planWaypoints(waypoints: Plan["waypoints"]) {
  return waypoints.map(({ longitude, latitude, straight }) =>
    straight ? { longitude, latitude, straight } : { longitude, latitude },
  );
}

/** What a save sends, the publication aside; also what tells an edited plan from its stored one. */
function planBody(
  plan: Pick<Plan, "name" | "profile" | "cues" | "waypoints"> & { avoid?: Plan["avoid"] },
) {
  const avoid = plan.avoid ?? [];
  return {
    name: plan.name.trim(),
    profile: plan.profile,
    cues: plan.cues,
    waypoints: planWaypoints(plan.waypoints),
    ...(avoid.length === 0 ? {} : { avoid: planAvoid(avoid) }),
  };
}

/** What the routing engine is asked about; the service keeps a plan's line while none of it changes. */
function sameRouting(state: PlannerState, plan: Plan): boolean {
  const routing = ({ profile, waypoints, avoid }: Parameters<typeof planBody>[0]) =>
    JSON.stringify([profile, planWaypoints(waypoints), planAvoid(avoid ?? [])]);

  return routing(state) === routing(plan);
}

function planAvoid(avoid: NonNullable<Plan["avoid"]>) {
  return avoid.map(({ longitude, latitude, radiusMetres }) => ({
    longitude,
    latitude,
    radiusMetres,
  }));
}

const EARTH_METRES_PER_DEGREE = 111_320;
const AVOID_CIRCLE_VERTICES = 64;

/** A polygon approximating a circle of `radiusMetres`, for a fill the router's own math never draws. */
function avoidCirclePolygon(area: PlannerAvoid): Position[] {
  const latitudeDelta = area.radiusMetres / EARTH_METRES_PER_DEGREE;
  const longitudeDelta =
    area.radiusMetres / (EARTH_METRES_PER_DEGREE * Math.cos((area.latitude * Math.PI) / 180));

  return Array.from({ length: AVOID_CIRCLE_VERTICES + 1 }, (_, index) => {
    const angle = (index / AVOID_CIRCLE_VERTICES) * 2 * Math.PI;

    return [
      area.longitude + longitudeDelta * Math.cos(angle),
      area.latitude + latitudeDelta * Math.sin(angle),
    ] as Position;
  });
}

const AVOID_MIN_METRES = 10;
const AVOID_MAX_METRES = 5000;

/** The point on an avoided circle's eastern edge, where its resize handle sits. */
function avoidEdge(area: PlannerAvoid): { longitude: number; latitude: number } {
  return {
    longitude:
      area.longitude +
      area.radiusMetres / (EARTH_METRES_PER_DEGREE * Math.cos((area.latitude * Math.PI) / 180)),
    latitude: area.latitude,
  };
}

/** The radius a handle dragged to `edge` gives an area, clamped to what the service accepts. */
export function avoidRadiusTo(
  area: { longitude: number; latitude: number },
  edge: { longitude: number; latitude: number },
): number {
  const x =
    (edge.longitude - area.longitude) *
    EARTH_METRES_PER_DEGREE *
    Math.cos((area.latitude * Math.PI) / 180);
  const y = (edge.latitude - area.latitude) * EARTH_METRES_PER_DEGREE;

  return Math.round(Math.min(AVOID_MAX_METRES, Math.max(AVOID_MIN_METRES, Math.hypot(x, y))));
}

/**
 * The stretch of line a folded run of waypoints covers, drawn over the route while its row is
 * hovered. Nothing is drawn while the line was routed for other waypoints than the run's own.
 * Its layer mounts with the hover: the route's own mount again after every edit, and MapLibre
 * stacks a new layer above those already there.
 */
function HiddenRunLayer({
  line,
  preview,
  run,
  waypoints,
  routedFor,
}: {
  line: Position[];
  preview: PlanRoutePreview | null;
  run: HiddenRun | null;
  waypoints: PlannerWaypoint[];
  routedFor: PlannerWaypoint[] | null;
}) {
  const colour = useThemeColour("--accent", "#2f6fdb");
  const current =
    run !== null &&
    waypoints
      .slice(run.from - 1, run.to + 2)
      .every((waypoint, offset) => samePlace(routedFor?.[run.from - 1 + offset], waypoint));
  const progress = current ? preview?.waypointProgress : undefined;
  const start = run ? progress?.[run.from - 1]?.distanceMetres : undefined;
  const end = run ? progress?.[run.to + 1]?.distanceMetres : undefined;
  const range = start === undefined || end === undefined ? null : coordinateRange(line, start, end);
  const data = {
    type: "FeatureCollection" as const,
    features: range
      ? [
          {
            type: "Feature" as const,
            properties: {},
            geometry: {
              type: "LineString" as const,
              coordinates: line.slice(range.startIndex, range.endIndex + 1),
            },
          },
        ]
      : [],
  };

  return (
    <Source id="plan-hidden-run" type="geojson" data={data}>
      {run ? (
        <Layer
          id="plan-hidden-run-line"
          type="line"
          layout={{ "line-cap": "round", "line-join": "round" }}
          paint={{ "line-color": colour, "line-width": 7, "line-opacity": 0.9 }}
        />
      ) : null}
    </Source>
  );
}

/**
 * The route a copy was traced along, a quiet line under the plan. It
 * stays mounted while hidden: a layer mounted later would draw over the plan.
 */
function CopiedRouteLayer({ route, visible }: { route: Position[]; visible: boolean }) {
  const colour = useThemeColour("--ink-2", "#6e6d6a");
  const data = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: { type: "LineString" as const, coordinates: route },
    }),
    [route],
  );

  return (
    <Source id="plan-copied-route" type="geojson" data={data}>
      <Layer
        id="plan-copied-route-line"
        type="line"
        layout={{
          "line-cap": "round",
          "line-join": "round",
          visibility: visible ? "visible" : "none",
        }}
        paint={{ "line-color": colour, "line-width": 3, "line-opacity": 0.7 }}
      />
    </Source>
  );
}

/** Stretches of the plan something is wrong with, drawn over its line in the alert tone. */
function AlertStretches({ id, stretches }: { id: string; stretches: Position[][] }) {
  const colour = useThemeColour("--alert", "#c0392b");
  const casing = useThemeColour("--panel", "#ffffff");
  const data = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: { type: "MultiLineString" as const, coordinates: stretches },
    }),
    [stretches],
  );

  return (
    <Source id={id} type="geojson" data={data}>
      <Layer
        id={`${id}-casing`}
        type="line"
        layout={{ "line-cap": "round", "line-join": "round" }}
        paint={{ "line-color": casing, "line-width": 10 }}
      />
      <Layer
        id={`${id}-line`}
        type="line"
        layout={{ "line-cap": "round", "line-join": "round" }}
        paint={{ "line-color": colour, "line-width": 7 }}
      />
    </Source>
  );
}

/** The circles a plan keeps its route out of, filled and outlined in the alert tone. */
function AvoidAreasLayer({ areas }: { areas: PlannerAvoid[] }) {
  const colour = useThemeColour("--alert", "#c0392b");
  const data = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: {
        type: "MultiPolygon" as const,
        coordinates: areas.map((area) => [avoidCirclePolygon(area)]),
      },
    }),
    [areas],
  );

  if (areas.length === 0) {
    return null;
  }

  return (
    <Source id="plan-avoid" type="geojson" data={data}>
      <Layer
        id="plan-avoid-fill"
        type="fill"
        paint={{ "fill-color": colour, "fill-opacity": 0.18 }}
      />
      <Layer
        id="plan-avoid-outline"
        type="line"
        paint={{ "line-color": colour, "line-width": 2 }}
      />
    </Source>
  );
}

/** A stored plan's waypoints under the ids `load` gives them. */
function identified(waypoints: Plan["waypoints"]): PlannerWaypoint[] {
  return waypoints.map((waypoint, id) => ({ ...waypoint, id }));
}

function waypointPositions(waypoints: Array<{ longitude: number; latitude: number }>): Position[] {
  return waypoints.map(({ longitude, latitude }) => [longitude, latitude]);
}

/** The one-shot framing of an opened plan or seed: later edits never move the camera. */
function framing(planId: number | null, plan: Plan | PlannerSeed): PlannerFraming {
  const line = "geometry" in plan ? positions(previewFrom(plan)) : [];
  const coordinates = line.length > 1 ? line : waypointPositions(plan.waypoints);

  return {
    planId,
    bounds: rangeBounds(coordinates, { startIndex: 0, endIndex: coordinates.length - 1 }),
  };
}

interface PlannerFraming {
  planId: number | null;
  bounds: BoundingBox | null;
}

/** Stands in for the pressed waypoint, which has no id until the click places it. */
const PRESSED_ID = -1;

/** Markers sit inside the canvas container, so MapLibre reports a press on one as a press on the map. */
function onMarker({ target }: MouseEvent): boolean {
  return target instanceof Element && target.closest(".maplibregl-marker") !== null;
}

/** Where a new waypoint goes: appended with Alt or while there is no line yet, otherwise into the nearest leg. */
function placementIndex(
  waypoints: PlannerState["waypoints"],
  waypoint: { longitude: number; latitude: number },
  append: boolean,
): number {
  return append || waypoints.length < 2 ? waypoints.length : insertionIndex(waypoints, waypoint);
}

/** The plan's own figures, on the strip beneath the map where the chart is. */
function PlanFigures({ preview }: { preview: PlanRoutePreview | null }) {
  if (!preview) {
    return null;
  }
  const figure = (icon: ReactNode, value: string) => (
    <span className="flex items-baseline gap-1 text-[var(--ink-2)]">
      {icon}
      <span className="font-medium text-[var(--ink)] tabular-nums">{value}</span>
    </span>
  );

  return (
    <output aria-label="Planned route summary" className="flex items-center gap-4 text-sm">
      <span className="font-semibold text-base tabular-nums">
        {formatDistance(preview.distanceMetres)}
      </span>
      {figure(
        <IconArrowUpRight size={14} stroke={1.8} aria-hidden="true" />,
        formatAscent(preview.ascentMetres),
      )}
      {preview.descentMetres === undefined
        ? null
        : figure(
            <IconArrowDownRight size={14} stroke={1.8} aria-hidden="true" />,
            formatAscent(preview.descentMetres),
          )}
      {preview.movingSeconds === undefined
        ? null
        : figure(
            <IconClock size={14} stroke={1.8} aria-hidden="true" />,
            formatDuration(Math.round(preview.movingSeconds / 60) * 60),
          )}
      {pushingMetres(preview) > 0 ? (
        <span title="Walked, where bicycles are refused">
          {figure(
            <IconWalk size={14} stroke={1.8} aria-label="Walked" />,
            formatDistance(pushingMetres(preview)),
          )}
        </span>
      ) : null}
    </output>
  );
}

function PlannerHistoryControls({
  state,
  dispatch,
  locked,
  wide,
  children,
}: Pick<PlannerSidebarProps, "state" | "dispatch"> & {
  locked: boolean;
  /** Whether a phone's bar reaches across the map, which the place search needs. */
  wide: boolean;
  children?: ReactNode;
}) {
  const narrow = useNarrowViewport();

  return (
    <div
      className={cn(
        "pointer-events-auto absolute top-3 left-3 z-10 flex items-center gap-2",
        narrow && "left-[calc(0.75rem+var(--map-safe-left))] flex-wrap",
        // The bar's empty space lies over the map's own controls. A disabled button
        // still takes its press, or the map under it would place a waypoint.
        narrow &&
          wide &&
          "pointer-events-none right-[calc(0.75rem+env(safe-area-inset-right))] [&>*]:pointer-events-auto!",
      )}
    >
      <ButtonGroup
        aria-label="Planner history"
        orientation="horizontal"
        className="divide-x divide-[var(--rule)] rounded-[9px] bg-[var(--panel)] shadow-[var(--shadow)] ring-1 ring-[var(--rule)] ring-inset [&>*:not(:first-child)]:rounded-l-none [&>*:not(:last-child)]:rounded-r-none"
      >
        <Button
          variant="ghost"
          icon={<IconArrowBackUp stroke={1.6} />}
          disabled={locked || state.past.length === 0}
          aria-label="Undo"
          title="Undo"
          onClick={() => dispatch({ type: "undo" })}
        />
        <Button
          variant="ghost"
          icon={<IconArrowForwardUp stroke={1.6} />}
          disabled={locked || state.future.length === 0}
          aria-label="Redo"
          title="Redo"
          onClick={() => dispatch({ type: "redo" })}
        />
      </ButtonGroup>
      <Button
        variant="panel"
        icon={<IconArrowsExchange stroke={1.6} />}
        disabled={locked || state.waypoints.length < 2}
        aria-label="Reverse"
        title="Reverse"
        onClick={() => dispatch({ type: "reverse" })}
      />
      <Button
        variant="panel"
        icon={<IconRepeat stroke={1.6} />}
        disabled={locked || !canCloseLoop(state.waypoints)}
        aria-label="Close loop"
        title="Close loop"
        onClick={() => dispatch({ type: "closeLoop" })}
      />
      {children}
    </div>
  );
}

const STOPS = [
  { key: "profile", label: "Profile", icon: <IconMountain size={14} stroke={1.8} /> },
  { key: "ground", label: "Ground", icon: <IconRoad size={14} stroke={1.8} /> },
] as const;

/** The surface's own rows beside the steepness bands, over the ribbon that places them. */
function GroundStop({
  surface,
  line,
  walkedMetres,
}: {
  surface: SurfaceSummary;
  line: Position[];
  walkedMetres: number;
}) {
  const rows = useMemo(
    () => [
      ...surfaceEntries(surface),
      ...steepnessEntries(gradientSharesBySign(line), surface.totalMetres).filter(
        (entry) => entry.share > 0.005,
      ),
      ...(walkedMetres > 0 ? [{ label: "Walked", metres: walkedMetres, colour: "--ink-2" }] : []),
    ],
    [surface, line, walkedMetres],
  );

  return (
    <div className="flex flex-col gap-3 py-3">
      <GroundRibbon
        segments={groundSegments(surface)}
        surface={surface}
        highlight={null}
        onHighlightChange={() => {}}
      />
      <div className="grid grid-cols-2 gap-x-6 gap-y-1 text-sm tabular-nums">
        {rows.map((entry) => (
          <span key={entry.label} className="flex items-center gap-2">
            <span
              aria-hidden="true"
              className="size-2.5 shrink-0 rounded-[3px]"
              style={{ background: `var(${entry.colour})` }}
            />
            <span className="flex-1 truncate text-[var(--ink-2)]">{entry.label}</span>
            <span>{formatDistance(entry.metres)}</span>
          </span>
        ))}
      </div>
    </div>
  );
}

/**
 * The strip beneath the map: the plan's figures, and the ground it covers read
 * either as its profile or as its surface. The stop switcher appears only
 * where there is a second stop to switch to — a deployment with no surface map
 * classifies nothing, and a lone tab is not a choice.
 */
function PlannerDock({
  open,
  onOpenChange,
  preview,
  profile,
  line,
  activeMetres,
  onActiveChange,
  stale,
}: {
  /** Whether what is shown belongs to an older route than the one being calculated. */
  stale: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  preview: PlanRoutePreview | null;
  profile: ReturnType<typeof buildProfile>;
  line: Position[];
  activeMetres: number | null;
  onActiveChange: (metres: number | null) => void;
}) {
  const [stop, setStop] = useState<"profile" | "ground">("profile");
  const surface = useMemo(
    () =>
      preview?.surface && preview.surface.matchedMetres > 0
        ? summariseSurface(line, preview.surface.ranges)
        : null,
    [line, preview],
  );
  // A phone's drawer scrolls, so it shows both stops and needs neither tabs nor a fold.
  const narrow = useNarrowViewport();
  // A plan whose ground is unclassified falls back to its profile, including
  // one that was classified until its waypoints moved off the mapped region.
  const showing = surface === null || narrow ? "profile" : stop;

  return (
    <section
      aria-label="Planned route"
      className="border-[var(--rule)] border-t bg-[var(--panel)] px-4 py-2"
    >
      <Tabs.Root value={showing} onValueChange={(next) => setStop(next as "profile" | "ground")}>
        <div className="flex items-center justify-between gap-3">
          {preview ? (
            <div className={cn("transition-opacity", stale && "opacity-40")}>
              <PlanFigures preview={preview} />
            </div>
          ) : (
            <span className="font-medium text-sm">Elevation</span>
          )}
          {narrow ? null : (
            <div className="flex items-center gap-2">
              {surface === null ? null : (
                <SegmentedTrack active={showing}>
                  <Tabs.List className="contents">
                    {STOPS.map((item) => (
                      <Tabs.Tab
                        key={item.key}
                        value={item.key}
                        data-segment={item.key}
                        className={segmentClass("sm")}
                      >
                        {item.icon}
                        <SegmentLabel>{item.label}</SegmentLabel>
                      </Tabs.Tab>
                    ))}
                  </Tabs.List>
                </SegmentedTrack>
              )}
              <Button
                variant="ghost"
                icon={
                  open ? (
                    <IconLayoutBottombarCollapse stroke={1.6} />
                  ) : (
                    <IconMountain stroke={1.6} />
                  )
                }
                aria-expanded={open}
                aria-label={open ? "Hide the route detail" : "Show the route detail"}
                onClick={() => onOpenChange(!open)}
              >
                {open ? "Hide" : "Show"}
              </Button>
            </div>
          )}
        </div>
        {open || narrow ? (
          <div className={cn("transition-opacity", stale && "opacity-40")}>
            <Tabs.Panel value="profile">
              <ElevationProfile
                title="Planned route elevation"
                profile={profile}
                activeMetres={activeMetres}
                onActiveChange={onActiveChange}
              />
            </Tabs.Panel>
            {surface !== null && narrow ? (
              <div className="mt-2 border-[var(--rule)] border-t pt-2">
                <p className="font-medium text-sm">Ground</p>
                <GroundStop surface={surface} line={line} walkedMetres={pushingMetres(preview)} />
              </div>
            ) : null}
            {surface === null || narrow ? null : (
              <Tabs.Panel value="ground">
                <GroundStop surface={surface} line={line} walkedMetres={pushingMetres(preview)} />
              </Tabs.Panel>
            )}
          </div>
        ) : null}
      </Tabs.Root>
    </section>
  );
}

/** The admin-only planning route. Its guard lives in `App`, beside the other client routes. */
export function PlanPage() {
  const { planId: value } = useParams();
  const planId = value && /^\d+$/.test(value) ? Number(value) : null;
  const location = useLocation();
  const copySeed = planId === null && isPlannerSeed(location.state) ? location.state : null;
  // A new plan whose publishing failed arrives here with the reason, since the remount clears errors.
  const handedError =
    planId !== null &&
    typeof (location.state as { publishError?: unknown } | null)?.publishError === "string"
      ? (location.state as { publishError: string }).publishError
      : null;
  const config = useQuery(webUIConfigQuery());
  const enabledRegions = useQuery(settingsQuery()).data?.surface?.regions ?? [];
  const regionBorders = useQuery({
    ...regionBordersQuery(enabledRegions),
    enabled: enabledRegions.length > 0,
  });
  // Null while nothing is limited, or not known to be: the service refuses what this misses.
  const borders = enabledRegions.length > 0 ? (regionBorders.data ?? null) : null;
  const borderless = borderlessNotice(enabledRegions, borders);
  // Where a waypoint was last refused, until the next press or edit.
  const [refused, setRefused] = useState<{ longitude: number; latitude: number } | null>(null);
  const liesOutside = (point: { longitude: number; latitude: number }) =>
    borders !== null && !insideRegions(point, borders);
  const refuses = (point: { longitude: number; latitude: number }) => {
    const outside = liesOutside(point);
    setRefused(outside ? { longitude: point.longitude, latitude: point.latitude } : null);
    return outside;
  };
  const plan = useGetPlan(planId ?? 0, { query: { enabled: planId !== null } });
  const create = useCreatePlan();
  const replace = useReplacePlan();
  const remove = useDeletePlan();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [state, dispatch] = useReducer(plannerReducer, initialPlannerState);
  const [preview, setPreview] = useState<PlanRoutePreview | null>(null);
  const [previewError, setPreviewError] = useState<PreviewError | null>(null);
  const [engineBusy, setEngineBusy] = useState<EngineBusyState | null>(null);
  // Whether the shown route answers an older request than the plan now makes, and what the last answer changed.
  const [outdated, setOutdated] = useState(false);
  const [change, setChange] = useState<RouteChange | null>(null);
  const untouched = useRef(true);
  untouched.current = state.past.length === 0 && state.future.length === 0;
  const [saveError, setSaveError] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [activeMetres, setActiveMetres] = useState<number | null>(null);
  const [dockOpen, setDockOpen] = useState(true);
  const [turnsOpen, setTurnsOpen] = useState(false);
  const [selectedTurn, setSelectedTurn] = useState<number | null>(null);
  // Counts the turns left again, each of which frames the whole plan.
  const [turnsLeft, setTurnsLeft] = useState(0);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const drawerTrigger = useRef<HTMLButtonElement>(null);
  const turnCard = useRef<HTMLElement>(null);
  const turnRow = useRef<HTMLElement>(null);
  const [avoidArmed, setAvoidArmed] = useState(false);
  const [focusId, setFocusId] = useState<number | null>(null);
  const [hiddenRun, setHiddenRun] = useState<HiddenRun | null>(null);
  // The waypoints the preview was routed for, so a leg they no longer match is drawn straight.
  const [routedFor, setRoutedFor] = useState<PlannerWaypoint[] | null>(null);
  const [morphing, setMorphing] = useState(false);
  // A waypoint mid-drag, so its legs follow the pointer before the router sees it.
  const [dragged, setDragged] = useState<{
    id: number;
    longitude: number;
    latitude: number;
  } | null>(null);
  // A waypoint pressed onto the map but not yet let go of, drawn with its legs until the click lands.
  const [pressed, setPressed] = useState<{
    index: number;
    longitude: number;
    latitude: number;
  } | null>(null);
  const pressing = pressed !== null;
  useEffect(() => {
    if (!pressing) {
      return;
    }
    // A press let go of off the map brings no click. One on it does, right after
    // the mouseup, so the ghost waits for that click to replace it.
    const onRelease = () => window.setTimeout(() => setPressed(null));
    window.addEventListener("mouseup", onRelease, true);

    return () => window.removeEventListener("mouseup", onRelease, true);
  }, [pressing]);
  // A resize handle mid-drag: where it is, so the marker and the circle follow it.
  const [resizing, setResizing] = useState<{
    id: number;
    longitude: number;
    latitude: number;
  } | null>(null);
  // An avoided area's centre mid-drag, so its circle and resize handle move along.
  const [draggedAvoid, setDraggedAvoid] = useState<{
    id: number;
    longitude: number;
    latitude: number;
  } | null>(null);
  useEscapeKey(avoidArmed, () => setAvoidArmed(false));
  // Below the breakpoint the strip lives in the Drawer, so it never resizes the map.
  const narrow = useNarrowViewport();
  const low = useLowViewport();
  const [savedPlan, setSavedPlan] = useState<Plan | null>(null);
  const { mutate: previewRoute } = usePreviewPlanRoute();
  const loaded = useRef<string | null>(null);
  const initialViewport = useRef<PlannerFraming | null>(null);
  // Set once the admin has moved the map or the plan: from then on the camera is theirs.
  const cameraTaken = useRef(false);
  const fitRevision = useRef(0);
  const hydrating = useRef(planId !== null);
  // A copy still being traced along the route it copies, advanced once per preview.
  const trace = useRef<TraceProgress | null>(null);
  const [tracing, setTracing] = useState(false);
  // Why a trace is holding its place until resumed: the admin paused it, or the engine asked for a retry.
  const [tracePause, setTracePause] = useState<TracePause>(null);
  const [tracePhase, setTracePhase] = useState<"add" | "prune">("add");
  const [previewRetry, setPreviewRetry] = useState(0);
  // The trace's own waypoint count when it started, and the most it ever reached mid-trace.
  const traceSeedCount = useRef(0);
  const tracePeakCount = useRef(0);
  const traceStartedAt = useRef(0);
  // Time a trace spent paused, which its reported duration leaves out, and when the current pause began.
  const tracePausedMs = useRef(0);
  const tracePausedSince = useRef<number | null>(null);
  // Rounds a trace has routed, its seed among them; a retry after a busy engine repeats a round.
  const traceRounds = useRef(0);
  const [traceSummary, setTraceSummary] = useState<TraceSummary | null>(null);
  const [copiedRoute, setCopiedRoute] = useState<Position[] | null>(null);
  // A running trace owns the plan: the admin pauses or cancels it before editing,
  // and an edit made while paused ends it, since it can only continue from its own waypoints.
  const locked = tracing && tracePause === null;
  const endTrace = () => {
    trace.current = null;
    setTracing(false);
    setTracePause(null);
  };
  const edit: typeof dispatch = (action) => {
    if (locked) {
      return;
    }
    setRefused(null);
    // An edit that changes nothing leaves a paused trace to resume.
    const next = plannerReducer(state, action);
    if (trace.current && next !== state) {
      endTrace();
    }
    if (next.waypoints !== state.waypoints || next.avoid !== state.avoid) {
      cameraTaken.current = true;
    }
    // A finished trace's summary describes the route as traced, and covers the bars over the map.
    if (
      next.waypoints !== state.waypoints ||
      next.avoid !== state.avoid ||
      next.profile !== state.profile
    ) {
      setTraceSummary(null);
      // The turn at that place in the list may be another one now.
      closeTurn();
    } else if (!next.cues) {
      closeTurn();
    }
    dispatch(action);
  };
  const [copiedRouteShown, setCopiedRouteShown] = useState(true);
  const request = useRef(0);
  const queryPlan = plan.data?.data;
  const loadedPlan =
    savedPlan?.id === planId ? savedPlan : queryPlan?.id === planId ? queryPlan : undefined;
  const [themeChoice] = useThemeChoice();
  const [basemapChoice, chooseBasemap] = useBasemapChoice();
  const [basemapPickerOpen, setBasemapPickerOpen] = useState(false);
  const prefersDark = usePrefersDarkScheme();
  const basemap = config.data
    ? basemapFor(config.data, resolvesDark(themeChoice, prefersDark), basemapChoice)
    : null;
  // Only a blank draft frames the rider's own position; a plan or seed keeps
  // its own framing, and the request is not made until a blank one is shown.
  const position = useStartupLocation(planId === null && copySeed === null);
  const locationBox = useMemo(() => (position ? boxAround(position) : null), [position]);
  const regionBox = useMemo(() => (borders ? regionsBox(borders) : null), [borders]);
  const blankBox = useRef<BoundingBox | null>(null);

  useEffect(() => {
    loaded.current = null;
    initialViewport.current = null;
    cameraTaken.current = false;
    hydrating.current = planId !== null;
    request.current += 1;
    setSavedPlan(null);
    dispatch({ type: "reset" });
    trace.current = null;
    if (planId === null) {
      setPreview(null);
      if (copySeed) {
        const { trace: seedTrace, ...seed } = copySeed;
        initialViewport.current = framing(null, seed);
        dispatch({ type: "load", plan: seed });
        trace.current = seedTrace ? startTrace(seedTrace) : null;
      }
    }
    setTracing(trace.current !== null);
    setTracePause(null);
    setTracePhase("add");
    traceSeedCount.current = trace.current?.indices.length ?? 0;
    tracePeakCount.current = trace.current?.indices.length ?? 0;
    traceStartedAt.current = trace.current ? Date.now() : 0;
    tracePausedMs.current = 0;
    tracePausedSince.current = null;
    traceRounds.current = trace.current ? 1 : 0;
    setTraceSummary(null);
    setCopiedRoute(trace.current?.route ?? null);
    setCopiedRouteShown(true);
    setPreviewError(null);
    setSaveError(handedError);
    setRefused(null);
    setActiveMetres(null);
    setFocusId(null);
    setHiddenRun(null);
    setTurnsOpen(false);
    setSelectedTurn(null);
    setRoutedFor(null);
    setMorphing(false);
  }, [copySeed, planId, handedError]);

  useEffect(() => {
    if (!loadedPlan) {
      return;
    }
    const key = `${loadedPlan.id}/${loadedPlan.version}`;
    if (loaded.current === key) {
      return;
    }
    loaded.current = key;
    if (initialViewport.current?.planId !== loadedPlan.id) {
      initialViewport.current = framing(loadedPlan.id, loadedPlan);
    }
    dispatch({ type: "load", plan: loadedPlan });
    setPreview(previewFrom(loadedPlan));
    setRoutedFor(identified(loadedPlan.waypoints));
  }, [loadedPlan]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: previewRetry is read nowhere in the body; it asks again for the same waypoints once the engine was busy.
  useEffect(() => {
    setEngineBusy(null);
    setChange(null);
    setOutdated(false);
    if (planId !== null && !loadedPlan) {
      request.current += 1;
      return;
    }
    if (state.waypoints.length < 2) {
      request.current += 1;
      if (!hydrating.current) {
        setPreview(null);
      }
      setPreviewError(null);
      return;
    }
    hydrating.current = false;
    if (loadedPlan?.outside && sameRouting(state, loadedPlan)) {
      // The service keeps this line as it is stored and refuses to route it again.
      request.current += 1;
      setPreview(previewFrom(loadedPlan));
      setRoutedFor(state.waypoints);
      setPreviewError(null);
      return;
    }
    setOutdated(true);
    setPreviewError(null);
    const current = ++request.current;
    // An opened or just saved plan is asked for again too: only worth a word if its figures moved.
    const quiet = untouched.current;
    const requested = state.waypoints;
    let timeout: number | undefined;
    const ask = (retries: number) => {
      previewRoute(
        {
          data: {
            profile: state.profile,
            waypoints: planWaypoints(state.waypoints),
            ...(state.avoid.length === 0 ? {} : { avoid: planAvoid(state.avoid) }),
          },
        },
        {
          onSuccess: (response) => {
            if (request.current === current) {
              setMorphing(
                pending.current ||
                  JSON.stringify(response.data.geometry) !==
                    JSON.stringify(previewRef.current?.geometry),
              );
              setOutdated(false);
              const changed = routeChange(previewRef.current, response.data);
              // A trace reports its own end.
              setChange(
                trace.current !== null || (quiet && !changed.first && !changesFigures(changed))
                  ? null
                  : changed,
              );
              setPreview(response.data);
              setRoutedFor(requested);
              setPreviewError(null);
              setEngineBusy(null);
            }
          },
          onError: (error) => {
            if (request.current !== current) {
              return;
            }
            const busy = error instanceof ApiError && error.code === "routing_busy";
            if (busy && trace.current === null) {
              const wait = RETRY_WAITS_MS[retries];
              setPreviewError(null);
              setEngineBusy({ retry: wait === undefined ? null : retries + 1 });
              if (wait !== undefined) {
                timeout = window.setTimeout(() => ask(retries + 1), wait);
              }
              return;
            }
            setEngineBusy(null);
            setPreviewError({
              message: errorMessage(error),
              outside: error instanceof ApiError && error.code === "outside_regions",
            });
            if (busy) {
              setTracePause("busy");
            }
          },
        },
      );
    };
    timeout = window.setTimeout(() => ask(0), 300);

    return () => window.clearTimeout(timeout);
  }, [loadedPlan, planId, previewRoute, state.profile, state.waypoints, state.avoid, previewRetry]);

  useEffect(() => {
    if (tracePause !== null) {
      tracePausedSince.current ??= Date.now();
    } else if (tracePausedSince.current !== null) {
      tracePausedMs.current += Date.now() - tracePausedSince.current;
      tracePausedSince.current = null;
    }
  }, [tracePause]);

  const line = useMemo(() => positions(preview), [preview]);
  // A plan still routed as it was saved shows its stored turns, which are the ones in its course.
  const asSaved = loadedPlan !== undefined && sameRouting(state, loadedPlan);
  const turns = (asSaved ? loadedPlan.turns : preview?.turns) ?? NO_TURNS;
  const turnsShown = turnsOpen && state.cues && turns.length > 0;
  const shownTurn = turnsShown && selectedTurn !== null ? turns[selectedTurn] : undefined;
  // Once per routed line, not per redraw: the layer remounts on every settle.
  const strayed = useMemo(
    () => (copiedRoute ? deviationStretches(copiedRoute, line) : []),
    [copiedRoute, line],
  );

  const leaving = useMemo(
    () => (preview?.outside ?? []).map((at) => line.slice(at.startIndex, at.endIndex + 1)),
    [preview, line],
  );
  const outside = outsideNotice({
    borderless,
    refusal: previewError?.outside ? previewError.message : null,
    excursions: preview?.outside ?? [],
    stored: loadedPlan && sameRouting(state, loadedPlan) ? loadedPlan : null,
  });

  useEffect(() => {
    const progress = trace.current;
    if (
      !progress ||
      tracePause ||
      (previewError === null && (!preview || routedFor !== state.waypoints))
    ) {
      return;
    }
    const legs = !previewError
      ? routedLegs(
          line,
          preview?.waypointProgress?.map((at) => at.distanceMetres),
        )
      : null;
    const next = legs ? nextTraceStep(progress, legs) : null;
    if (!next || next.phase === "done") {
      trace.current = null;
      setTracing(false);
      // A routing error also ends the trace here, but with nothing to summarise.
      setTraceSummary(
        next && !previewError
          ? summariseTrace({
              route: progress.route,
              stretches: strayed,
              seed: traceSeedCount.current,
              peak: Math.max(tracePeakCount.current, next.indices.length),
              final: next.indices.length,
              rounds: traceRounds.current,
              seconds: Math.round(
                (Date.now() - traceStartedAt.current - tracePausedMs.current) / 1000,
              ),
              planMetres: preview?.distanceMetres ?? 0,
              incomplete: next.incomplete,
            })
          : null,
      );
      return;
    }
    tracePeakCount.current = Math.max(tracePeakCount.current, next.indices.length);
    const ids = new Map(progress.indices.map((index, at) => [index, state.waypoints[at]?.id]));
    // Spaced out, so a trace spends a public engine's quota no faster than it must.
    const round = window.setTimeout(() => {
      // Cancel ends the trace without re-running this effect, so a round already queued checks first.
      if (trace.current !== progress) {
        return;
      }
      trace.current = next;
      setTracePhase(next.phase === "prune" ? "prune" : "add");
      traceRounds.current += 1;
      dispatch({
        type: "trace",
        waypoints: next.indices.map((index) => {
          const [longitude, latitude] = next.route[index] ?? [0, 0];
          const id = ids.get(index);
          return id === undefined ? { longitude, latitude } : { longitude, latitude, id };
        }),
      });
    }, TRACE_ROUND_MS);

    return () => window.clearTimeout(round);
  }, [line, preview, previewError, routedFor, state.waypoints, tracePause, strayed]);
  const previewRef = useRef(preview);
  previewRef.current = preview;
  const shownWaypoints = useMemo(
    () =>
      dragged
        ? state.waypoints.map((waypoint) =>
            waypoint.id === dragged.id ? { ...waypoint, ...dragged } : waypoint,
          )
        : state.waypoints,
    [state.waypoints, dragged],
  );
  const shownAvoid = state.avoid.map((area) =>
    area.id === draggedAvoid?.id ? { ...area, ...draggedAvoid } : area,
  );
  const legWaypoints = useMemo(
    () =>
      pressed
        ? [
            ...shownWaypoints.slice(0, pressed.index),
            { id: PRESSED_ID, longitude: pressed.longitude, latitude: pressed.latitude },
            ...shownWaypoints.slice(pressed.index),
          ]
        : shownWaypoints,
    [shownWaypoints, pressed],
  );
  const legs = useMemo(
    () =>
      provisionalLegs(
        legWaypoints,
        routedFor,
        routedLegs(
          line,
          preview?.waypointProgress?.map((at) => at.distanceMetres),
        ),
        line,
      ),
    [legWaypoints, routedFor, line, preview],
  );
  const unsettled = legs.some((leg) => leg.provisional);
  const pending = useRef(unsettled);
  pending.current = unsettled;
  // The route's own overlay returns once every leg is routed and the morph into it has run.
  const settled = !unsettled && !morphing;
  const framed = initialViewport.current?.planId === planId ? initialViewport.current.bounds : null;
  // A position that arrives once the rider has started placing waypoints is too
  // late to frame: the camera is theirs by then.
  const blank = planId === null && copySeed === null && state.waypoints.length === 0;
  // The regions stand in for a position that is slow or refused. Once the map has
  // been moved, neither arriving late takes it back.
  if (!cameraTaken.current) {
    blankBox.current = locationBox ?? regionBox;
  }
  const viewportBounds = framed ?? (blank ? blankBox.current : null);
  const profile = useMemo(() => buildProfile(line), [line]);
  // The strip changes height when it folds and when a profile first fills it, and
  // the map re-frames after either while it still holds the opening framing.
  if (!cameraTaken.current) {
    fitRevision.current = narrow || !dockOpen ? 0 : profile ? 2 : 1;
  }
  const changed =
    !loadedPlan || JSON.stringify(planBody(state)) !== JSON.stringify(planBody(loadedPlan));
  const save = async (published: boolean) => {
    const data = { ...planBody(state), published };
    setSaveError(null);
    try {
      if (planId === null) {
        const response = await create.mutateAsync({ data });
        queryClient.invalidateQueries({ queryKey: getListPlansQueryKey() });
        // A create always stores a draft; publishing it is the replace that follows.
        let publishError: string | null = null;
        if (published) {
          await replace
            .mutateAsync({
              planId: response.data.id,
              data,
              headers: { "If-Match": String(response.data.version) },
            })
            .then((replaced) =>
              queryClient.setQueryData(getGetPlanQueryKey(response.data.id), replaced),
            )
            .catch((error: unknown) => {
              publishError = `Saved as a draft, but publishing failed: ${errorMessage(error)}`;
            });
        }
        navigate(`/plan/${response.data.id}`, {
          replace: true,
          ...(publishError === null ? {} : { state: { publishError } }),
        });
        return;
      }
      if (!loadedPlan) {
        return;
      }
      const response = await replace.mutateAsync({
        planId,
        data,
        headers: { "If-Match": String(loadedPlan.version) },
      });
      loaded.current = `${response.data.id}/${response.data.version}`;
      setSavedPlan(response.data);
      dispatch({ type: "load", plan: response.data });
      setPreview(previewFrom(response.data));
      setRoutedFor(identified(response.data.waypoints));
      queryClient.setQueryData(getGetPlanQueryKey(planId), response);
      queryClient.invalidateQueries({ queryKey: getListPlansQueryKey() });
      queryClient.invalidateQueries({ queryKey: getGetPlanDeliveryQueryKey(planId) });
      // A published plan is also a route, cached under its own keys by the route page.
      for (const query of [
        routesQuery(),
        routeGeometryQuery("local", planId, 1),
        routeClimbsQuery("local", planId, 1),
      ]) {
        queryClient.invalidateQueries({ queryKey: query.queryKey });
      }
    } catch (error) {
      setSaveError(errorMessage(error));
    }
  };
  // A waypoint lands where it was put at once, then settles onto the road beside
  // it when the service finds one; a failed lookup simply leaves it standing.
  const settleOnRoad = (id: number, waypoint: { longitude: number; latitude: number }) => {
    snapPlace(waypoint)
      .then((response) => {
        const place = response.data as SnappedPlace;
        if (place.snapped) {
          dispatch({
            type: "snap",
            id,
            from: waypoint,
            waypoint: { longitude: place.longitude, latitude: place.latitude },
          });
        }
      })
      .catch(() => {});
  };
  const addPlaces = (places: Array<{ longitude: number; latitude: number }>) => {
    const points = places
      .map(({ longitude, latitude }) => ({ longitude, latitude }))
      .filter((point) => !liesOutside(point));
    const [first] = places;
    if (points.length === 0) {
      setRefused(first ? { longitude: first.longitude, latitude: first.latitude } : null);
      return;
    }
    edit({ type: "insertMany", waypoints: points });
    points.slice(0, MAX_PLAN_WAYPOINTS - state.waypoints.length).forEach((point, offset) => {
      settleOnRoad(state.nextWaypointID + offset, point);
    });
    setFocusId(state.nextWaypointID);
  };
  const turnCardOpen = shownTurn !== undefined && !tracing;
  const selectTurn = (index: number, row?: HTMLElement) => {
    if (row) {
      turnRow.current = row;
    }
    setSelectedTurn(index);
    setActiveMetres(turns[index]?.distanceMetres ?? null);
    cameraTaken.current = true;
    setDrawerOpen(false);
  };
  const closeTurn = () => {
    if (shownTurn) {
      if (turnCard.current?.contains(document.activeElement)) {
        // A phone's list went with its Drawer or folded column, which leaves the control that opens it.
        turnRow.current?.focus();
        if (document.activeElement !== turnRow.current) {
          drawerTrigger.current?.focus();
        }
      }
      setSelectedTurn(null);
      setActiveMetres(null);
      setTurnsLeft((left) => left + 1);
    }
  };
  useEscapeKey(turnCardOpen, closeTurn);
  const progress = useRouteProgress(outdated && !tracing, change);
  const stale = progress?.phase === "updating";
  const saving = create.isPending || replace.isPending;
  const deletePlan = async () => {
    if (planId === null || !loadedPlan) {
      return;
    }
    setDeleteError(null);
    try {
      await remove.mutateAsync({ planId, headers: { "If-Match": String(loadedPlan.version) } });
      queryClient.invalidateQueries({ queryKey: getListPlansQueryKey() });
      navigate("/plan", { replace: true });
    } catch (error) {
      setDeleteError(errorMessage(error));
    }
  };

  if (planId !== null && (plan.isPending || plan.isError || !loadedPlan)) {
    return (
      <PageShell>
        {plan.isError ? (
          <Alert variant="destructive">
            <AlertTitle>Could not load plan</AlertTitle>
            <AlertDescription>{errorMessage(plan.error)}</AlertDescription>
          </Alert>
        ) : (
          <p className="text-sm text-[var(--ink-2)]">Loading plan…</p>
        )}
      </PageShell>
    );
  }

  return (
    <Layout
      drawerLabel="Plan a route"
      drawerTitle="Route planner"
      drawerOpen={drawerOpen}
      onDrawerOpenChange={setDrawerOpen}
      drawerFinalFocus={() => turnCard.current ?? true}
      drawerTriggerRef={drawerTrigger}
      workspaceLabel="Route planner controls"
      workspace="sidebar"
      map={
        <div
          className="planner-map relative size-full"
          data-place-search={config.data?.placeNames ? true : undefined}
        >
          {basemap ? (
            <CartographyProvider dark={basemap.dark}>
              <MapWidget
                styleUrl={basemap.styleUrl}
                ariaLabel="Plan route map"
                furniture={
                  <>
                    <ScaleControl position="bottom-left" unit="metric" />
                    <PlannerHistoryControls
                      state={state}
                      dispatch={edit}
                      locked={locked}
                      wide={config.data?.placeNames === true}
                    >
                      <Button
                        variant="panel"
                        icon={<IconBan stroke={1.8} />}
                        active={avoidArmed}
                        disabled={locked}
                        aria-pressed={avoidArmed}
                        aria-label={avoidArmed ? "Cancel avoiding an area" : "Avoid an area"}
                        title={
                          avoidArmed
                            ? "Click the map to place it, or Esc to cancel"
                            : "Avoid an area"
                        }
                        onClick={() => setAvoidArmed((armed) => !armed)}
                      />
                      {copiedRoute ? (
                        <Button
                          variant="panel"
                          icon={<IconRoute stroke={1.8} />}
                          active={copiedRouteShown}
                          aria-pressed={copiedRouteShown}
                          aria-label="Show the copied route"
                          title={
                            copiedRouteShown ? "Hide the copied route" : "Show the copied route"
                          }
                          onClick={() => setCopiedRouteShown((shown) => !shown)}
                        />
                      ) : null}
                      {config.data?.placeNames ? (
                        <PlaceSearch
                          onAdd={addPlaces}
                          disabled={locked}
                          limited={enabledRegions.length > 0}
                        />
                      ) : null}
                    </PlannerHistoryControls>
                    <MapControls>
                      <BasemapPicker
                        basemaps={config.data?.basemaps ?? []}
                        selectedName={basemap.name}
                        onSelect={chooseBasemap}
                        expanded={basemapPickerOpen}
                        onExpandedChange={setBasemapPickerOpen}
                      />
                    </MapControls>
                  </>
                }
                cursor={
                  locked ||
                  (turnCardOpen && !avoidArmed) ||
                  (state.waypoints.length === MAX_PLAN_WAYPOINTS && !avoidArmed)
                    ? ""
                    : "crosshair"
                }
                onMouseDown={(event) => {
                  if (
                    locked ||
                    turnCardOpen ||
                    avoidArmed ||
                    state.waypoints.length >= MAX_PLAN_WAYPOINTS ||
                    event.originalEvent.button !== 0 ||
                    onMarker(event.originalEvent)
                  ) {
                    return;
                  }
                  const point = unwrapped({
                    longitude: event.lngLat.lng,
                    latitude: event.lngLat.lat,
                  });
                  // Only the click says why: this press may yet become a pan.
                  setRefused(null);
                  if (liesOutside(point)) {
                    return;
                  }
                  setPressed({
                    ...point,
                    index: placementIndex(state.waypoints, point, event.originalEvent.altKey),
                  });
                }}
                // A press that becomes a pan places nothing.
                onMoveStart={(event) => {
                  setPressed(null);
                  if (event.originalEvent) {
                    cameraTaken.current = true;
                  }
                }}
                onClick={(event) => {
                  setPressed(null);
                  // With a turn's card open, a press on the map is a look around.
                  if (locked || (turnCardOpen && !avoidArmed) || onMarker(event.originalEvent)) {
                    return;
                  }
                  const point = unwrapped({
                    longitude: event.lngLat.lng,
                    latitude: event.lngLat.lat,
                  });
                  if (avoidArmed) {
                    edit({
                      type: "addAvoid",
                      longitude: point.longitude,
                      latitude: point.latitude,
                    });
                    setAvoidArmed(false);
                    return;
                  }
                  if (state.waypoints.length < MAX_PLAN_WAYPOINTS && refuses(point)) {
                    return;
                  }
                  edit({
                    type: "insert",
                    index: placementIndex(state.waypoints, point, event.originalEvent.altKey),
                    waypoint: point,
                  });
                  setFocusId(state.nextWaypointID);
                  settleOnRoad(state.nextWaypointID, point);
                }}
              >
                <MapViewport
                  bounds={viewportBounds}
                  maxZoom={framed ? ROUTE_MAX_ZOOM : LOCATION_ZOOM}
                  fitRevision={fitRevision.current}
                />
                <OutsideShade borders={borders} styleUrl={basemap.styleUrl} />
                {copiedRoute ? (
                  <CopiedRouteLayer route={copiedRoute} visible={copiedRouteShown} />
                ) : null}
                <RouteTransition
                  legs={legs}
                  morph={morphing}
                  visible={!settled}
                  onMorphed={() => setMorphing(false)}
                />
                {line.length > 1 && settled ? (
                  <RouteOverlay
                    coordinates={line}
                    surface={
                      preview?.surface && preview.surface.matchedMetres > 0
                        ? preview.surface.ranges
                        : undefined
                    }
                    profile={profile}
                    activeProfile={profile}
                    // The chosen turn has its own mark there, which the position's would cover.
                    activeMetres={activeMetres === shownTurn?.distanceMetres ? null : activeMetres}
                    onActiveChange={setActiveMetres}
                    showTerminals={false}
                  />
                ) : null}
                {line.length > 1 && settled && preview?.pushing ? (
                  <PushingLine line={line} pushing={preview.pushing} />
                ) : null}
                {copiedRouteShown &&
                settled &&
                previewError === null &&
                engineBusy === null &&
                strayed.length > 0 ? (
                  <AlertStretches id="plan-copied-route-deviations" stretches={strayed} />
                ) : null}
                {settled && previewError === null && leaving.length > 0 ? (
                  <AlertStretches id="plan-leaving" stretches={leaving} />
                ) : null}
                {line.length > 1 ? (
                  <HiddenRunLayer
                    line={line}
                    preview={preview}
                    run={settled ? hiddenRun : null}
                    waypoints={state.waypoints}
                    routedFor={routedFor}
                  />
                ) : null}
                {turnsShown && settled ? (
                  <TurnsOnMap line={line} turns={turns} shown={shownTurn} />
                ) : null}
                <TurnCamera
                  line={line}
                  turn={settled ? shownTurn : undefined}
                  left={turnsLeft}
                  offset={narrow || low ? TURN_OFFSET.cardBelow : TURN_OFFSET.cardAbove}
                />
                <AvoidAreasLayer
                  areas={shownAvoid.map((area) =>
                    area.id === resizing?.id
                      ? { ...area, radiusMetres: avoidRadiusTo(area, resizing) }
                      : area,
                  )}
                />
                {shownWaypoints.map((waypoint, index) => (
                  <Marker
                    key={waypoint.id}
                    longitude={waypoint.longitude}
                    latitude={waypoint.latitude}
                    draggable={!locked}
                    onDrag={(event) =>
                      setDragged({
                        id: waypoint.id,
                        ...unwrapped({ longitude: event.lngLat.lng, latitude: event.lngLat.lat }),
                      })
                    }
                    onDragEnd={(event) => {
                      const moved = unwrapped({
                        longitude: event.lngLat.lng,
                        latitude: event.lngLat.lat,
                      });
                      setDragged(null);
                      if (refuses(moved)) {
                        return;
                      }
                      edit({ type: "move", index, waypoint: moved });
                      setFocusId(waypoint.id);
                      if (!waypoint.straight) {
                        settleOnRoad(waypoint.id, moved);
                      }
                    }}
                  >
                    <span
                      role="img"
                      aria-label={waypointLabel(index, state.waypoints.length)}
                      onMouseEnter={() => setFocusId(waypoint.id)}
                      className="grid size-6 place-items-center rounded-full bg-[var(--accent)] text-xs font-semibold text-white shadow"
                    >
                      <WaypointMarker index={index} count={state.waypoints.length} />
                    </span>
                  </Marker>
                ))}
                {refused ? (
                  <RefusedPoint {...refused} reason={borderless ?? "Outside the enabled regions"} />
                ) : null}
                {pressed ? (
                  <Marker longitude={pressed.longitude} latitude={pressed.latitude}>
                    <span
                      aria-hidden="true"
                      className="block size-6 rounded-full border-2 border-white bg-[var(--accent)] opacity-60 shadow"
                    />
                  </Marker>
                ) : null}
                {shownAvoid.map((area) => (
                  <Marker
                    key={area.id}
                    longitude={area.longitude}
                    latitude={area.latitude}
                    draggable={!locked}
                    onDrag={(event) =>
                      setDraggedAvoid({
                        id: area.id,
                        ...unwrapped({ longitude: event.lngLat.lng, latitude: event.lngLat.lat }),
                      })
                    }
                    onDragEnd={(event) => {
                      const moved = unwrapped({
                        longitude: event.lngLat.lng,
                        latitude: event.lngLat.lat,
                      });
                      setDraggedAvoid(null);
                      edit({
                        type: "moveAvoid",
                        id: area.id,
                        longitude: moved.longitude,
                        latitude: moved.latitude,
                      });
                    }}
                  >
                    <span
                      role="img"
                      aria-label="Avoided area centre"
                      className="grid size-4 place-items-center rounded-full bg-[var(--alert)] shadow"
                    />
                  </Marker>
                ))}
                {shownAvoid.map((area) => {
                  const edge = resizing?.id === area.id ? resizing : avoidEdge(area);
                  return (
                    <Marker
                      key={`edge-${area.id}`}
                      longitude={edge.longitude}
                      latitude={edge.latitude}
                      draggable={!locked}
                      onDrag={(event) =>
                        setResizing({
                          id: area.id,
                          longitude: event.lngLat.lng,
                          latitude: event.lngLat.lat,
                        })
                      }
                      onDragEnd={(event) => {
                        setResizing(null);
                        edit({
                          type: "setAvoidRadius",
                          id: area.id,
                          radiusMetres: avoidRadiusTo(area, {
                            longitude: event.lngLat.lng,
                            latitude: event.lngLat.lat,
                          }),
                        });
                      }}
                    >
                      <span
                        role="img"
                        aria-label="Avoided area edge, drag to resize"
                        className="block size-3 cursor-ew-resize rounded-full border-2 border-[var(--alert)] bg-white shadow"
                      />
                    </Marker>
                  );
                })}
              </MapWidget>
            </CartographyProvider>
          ) : null}
          {turnCardOpen && selectedTurn !== null ? (
            <div
              className={cn(
                "absolute z-20",
                low
                  ? "bottom-[calc(0.75rem+env(safe-area-inset-bottom))] w-96"
                  : narrow
                    ? "right-[calc(0.75rem+env(safe-area-inset-right))] bottom-[calc(4rem+env(safe-area-inset-bottom))]"
                    : "-translate-x-1/2 top-16 left-1/2 w-[26rem] max-w-[calc(100%-7.5rem)]",
                // Beside the foot bar on a phone, and short of the map's controls in a slim window.
                low && (narrow ? "max-w-[calc(100%-10rem)]" : "left-3 max-w-[calc(100%-1.5rem)]"),
                narrow && "left-[calc(0.75rem+var(--map-safe-left))]",
                SIDEWAYS_FOOT,
              )}
            >
              <TurnCard
                ref={turnCard}
                turns={turns}
                index={selectedTurn}
                onSelect={selectTurn}
                onClose={closeTurn}
              />
            </div>
          ) : null}
          {tracing ? (
            <TraceStatus
              phase={tracePhase}
              waypoints={state.waypoints.length}
              pause={tracePause}
              onPause={() => setTracePause("user")}
              onResume={() => {
                if (tracePause === "busy") {
                  setPreviewError(null);
                  setPreviewRetry((retry) => retry + 1);
                }
                setTracePause(null);
              }}
              onCancel={endTrace}
            />
          ) : null}
          {traceSummary && !tracing ? (
            <TraceFinished summary={traceSummary} onDismiss={() => setTraceSummary(null)} />
          ) : null}
          {/* They share the card's place, so they wait for it to close. */}
          {progress && !turnCardOpen && engineBusy === null && previewError === null ? (
            <RouteProgressBar progress={progress} profile={state.profile} />
          ) : null}
          {engineBusy && !turnCardOpen ? (
            <EngineBusy {...engineBusy} onRetry={() => setPreviewRetry((retry) => retry + 1)} />
          ) : null}
          {previewError && !previewError.outside && tracePause !== "busy" ? (
            <Alert
              variant="destructive"
              className={cn(
                "absolute top-1/2 right-3 z-30 max-w-sm -translate-y-1/2",
                SIDEWAYS_FOOT,
                // The card has that place until it closes.
                turnCardOpen && "sideways:hidden",
              )}
            >
              <AlertTitle>Preview unavailable</AlertTitle>
              <AlertDescription>{previewError.message}</AlertDescription>
            </Alert>
          ) : null}
        </div>
      }
      dock={
        // On a low screen the strip leaves no room for a turn and its card.
        turnCardOpen && low && !narrow ? undefined : (
          <PlannerDock
            open={dockOpen}
            onOpenChange={setDockOpen}
            stale={stale}
            preview={preview}
            profile={profile}
            line={line}
            activeMetres={activeMetres}
            onActiveChange={setActiveMetres}
          />
        )
      }
    >
      <PlannerSidebar
        state={state}
        preview={preview}
        planId={planId}
        published={loadedPlan?.published ?? false}
        changed={changed}
        saving={saving}
        deleting={remove.isPending}
        deleteError={deleteError}
        saveError={saveError}
        outside={outside}
        focusId={focusId}
        routedFor={routedFor}
        stale={stale}
        turns={turns}
        turnsOpen={turnsShown}
        turnsStale={outdated && !asSaved}
        onTurnsOpenChange={(open) => {
          closeTurn();
          setTurnsOpen(open);
        }}
        selectedTurn={selectedTurn}
        onSelectTurn={selectTurn}
        onSave={(published) => void save(published)}
        onDelete={() => void deletePlan()}
        onHighlight={setHiddenRun}
        locked={locked}
        dispatch={edit}
      />
    </Layout>
  );
}
